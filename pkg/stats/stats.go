// Package stats counts the listeners of the streams. Listeners never wait for
// the database: what they did is collected in memory and written once a minute.
// Addresses are turned into a country and a pseudonym and then forgotten.
package stats

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const (
	// minSession is how long one has to listen to count as a listener; players
	// often open test connections.
	minSession = 10 * time.Second
	// rejoin is how long after a disconnect a new connection of the same
	// listener continues the session.
	rejoin = 30 * time.Second
	// sessionsPerAddress is the least number of new sessions of an address per
	// hour that are counted; more if the address may keep more connections.
	sessionsPerAddress = 200
	// maxQueue bounds what is kept while the database is away.
	maxQueue = 5000
	// writeTimeout ends the last write when the server stops.
	writeTimeout = 10 * time.Second
	// flushTimeout keeps a hanging database from stopping the collection.
	flushTimeout = 45 * time.Second
	// Different listeners are counted less often than the sums are written.
	daysEvery   = 5 * time.Minute
	monthsEvery = time.Hour
)

// Options configure a Service.
type Options struct {
	Store  *storage.Store
	Lang   i18n.Lang
	Logger *slog.Logger
	// Country returns the two letter code of an address, or "".
	Country func(netip.Addr) string
	// Now is replaced by tests.
	Now func() time.Time
}

// Service collects the statistics of all streams.
type Service struct {
	o   Options
	key []byte

	mu       sync.Mutex
	sessions map[sessionKey]*session
	// pending collects per stream what the next batch holds.
	pending map[uuid.UUID]*pending
	// connected counts the listeners per stream.
	connected map[uuid.UUID]int
	// since is the start of the current interval.
	since time.Time
	// opened counts new sessions per address in the current hour; addresses
	// are kept as pseudonyms only.
	opened     map[[16]byte]int
	openedHour time.Time

	// writeMu keeps flushes one after the other; it guards what follows.
	writeMu sync.Mutex
	queue   []storage.ListenerBatch
	number  int64
	// perAddress limits the new sessions of an address in this hour.
	perAddress int
	// days and months hold what has to be counted again.
	days, months               dirty
	daysCounted, monthsCounted time.Time
	stop                       context.CancelFunc
	stopped                    chan struct{}
}

// dirty is per stream the span of time whose listeners have to be counted.
type dirty map[uuid.UUID]span

type span struct{ first, last time.Time }

func (d dirty) add(stream uuid.UUID, at time.Time) {
	s, ok := d[stream]
	if !ok {
		s = span{at, at}
	}
	if at.Before(s.first) {
		s.first = at
	}
	if at.After(s.last) {
		s.last = at
	}
	d[stream] = s
}

type sessionKey struct {
	stream   uuid.UUID
	listener [16]byte
	format   string
	kbit     int
}

type session struct {
	id      uuid.UUID
	key     sessionKey
	country string
	started time.Time
	// sent counts bytes without the lock.
	sent  atomic.Int64
	total int64

	conns int
	// left is when the last connection ended.
	left time.Time
	// counted is up to when listening time was added.
	counted  time.Time
	listened time.Duration
	// unwritten is listening time that is not in a batch yet.
	unwritten time.Duration
	stored    bool
	// refused means the address opened too many sessions.
	refused bool
	// source stands for the address alone.
	source [16]byte
}

// account adds the listening time until now.
func (s *session) account(now time.Time) {
	if s.conns > 0 {
		if d := now.Sub(s.counted); d > 0 {
			s.listened += d
			// Every connection is listening time of its own.
			s.unwritten += d * time.Duration(s.conns)
		}
	}
	s.counted = now
}

type pending struct {
	hours  map[storage.ListenerHour]*storage.ListenerHour
	peak   int
	opened []storage.ListenerSession
	ended  []storage.ListenerEnd
}

// hour returns the sums of a country and variant.
func (p *pending) hour(country, format string, kbit int) *storage.ListenerHour {
	key := storage.ListenerHour{Country: country, Format: format, Bitrate: kbit}
	h := p.hours[key]
	if h == nil {
		h = &storage.ListenerHour{Country: country, Format: format, Bitrate: kbit}
		p.hours[key] = h
	}
	return h
}

// New creates the service; Start makes it write.
func New(o Options) *Service {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Lang == "" {
		o.Lang = i18n.Default
	}
	if o.Country == nil {
		o.Country = func(netip.Addr) string { return "" }
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Service{
		o:         o,
		sessions:  map[sessionKey]*session{},
		pending:   map[uuid.UUID]*pending{},
		connected: map[uuid.UUID]int{},
		opened:    map[[16]byte]int{},
		days:      dirty{},
		months:    dirty{},

		perAddress: sessionsPerAddress,
	}
}

// Load reads the secret and ends sessions a crash left open. It must run before
// the first listener.
func (s *Service) Load(ctx context.Context) error {
	key, err := s.o.Store.PseudonymKey(ctx)
	if err != nil {
		return err
	}
	if err := s.o.Store.CloseListenerSessions(ctx); err != nil {
		return err
	}
	streams, flushed, err := s.o.Store.RecentListenerStreams(ctx)
	if err != nil {
		return err
	}
	last, err := s.o.Store.LastListenerBatch(ctx)
	if err != nil {
		return err
	}
	// A crash may have come before the last count, which may have belonged to
	// the day or month before.
	for _, id := range streams {
		for _, d := range []dirty{s.days, s.months} {
			d.add(id, flushed.Add(-2*monthsEvery))
			d.add(id, flushed)
		}
	}
	settings, err := s.o.Store.GetSettings(ctx)
	if err != nil {
		return err
	}
	s.limit(settings)
	s.key, s.since = key, s.o.Now()
	// Numbers must grow even if the clock was set back.
	s.number = max(s.since.UnixNano(), last)
	return nil
}

// limit follows the connections an address may keep.
func (s *Service) limit(settings storage.Settings) {
	s.perAddress = max(sessionsPerAddress, 4*settings.MaxListenersPerIP)
}

// Start loads and writes every full minute until Close.
func (s *Service) Start(ctx context.Context) error {
	if err := s.Load(ctx); err != nil {
		return err
	}
	run, stop := context.WithCancel(context.Background())
	s.stop, s.stopped = stop, make(chan struct{})
	go func() {
		defer close(s.stopped)
		for {
			now := s.o.Now()
			select {
			case <-run.Done():
				return
			case <-time.After(now.Truncate(time.Minute).Add(time.Minute).Sub(now)):
			}
			s.Flush(run)
		}
	}()
	return nil
}

// Close writes what is left. All listeners must be gone.
func (s *Service) Close() {
	if s.stop == nil {
		return
	}
	s.stop()
	<-s.stopped
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	s.flush(ctx, true)
}

// pseudonym is the same for the same address and player, and cannot be turned
// back without the secret.
func (s *Service) pseudonym(bucket, userAgent string) (p [16]byte) {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(bucket))
	mac.Write([]byte{0})
	mac.Write([]byte(userAgent))
	copy(p[:], mac.Sum(nil))
	return p
}

func (s *Service) streamPending(id uuid.UUID) *pending {
	p := s.pending[id]
	if p == nil {
		p = &pending{hours: map[storage.ListenerHour]*storage.ListenerHour{}, peak: s.connected[id]}
		s.pending[id] = p
	}
	return p
}

// Conn is one connection of a listener.
type Conn struct {
	service *Service
	session *session
	done    bool
}

// Listen counts a new connection.
func (s *Service) Listen(stream uuid.UUID, format string, kbit int, address, userAgent string) *Conn {
	bucket := utils.AddressBucket(address)
	country := ""
	if ip, err := netip.ParseAddr(address); err == nil {
		country = s.o.Country(ip.Unmap())
	}
	key := sessionKey{stream, s.pseudonym(bucket, userAgent), format, kbit}

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.o.Now()
	sess := s.sessions[key]
	if sess == nil {
		sess = &session{id: uuid.New(), key: key, country: country, started: now, source: s.pseudonym(bucket, "")}
		s.sessions[key] = sess
	}
	sess.account(now)
	sess.conns++
	s.connected[stream]++
	p := s.streamPending(stream)
	p.peak = max(p.peak, s.connected[stream])
	return &Conn{service: s, session: sess}
}

// Sent adds bytes that went to the listener.
func (c *Conn) Sent(n int) { c.session.sent.Add(int64(n)) }

// Close ends the connection.
func (c *Conn) Close() {
	s := c.service
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.done {
		return
	}
	c.done = true
	now := s.o.Now()
	stream := c.session.key.stream
	s.streamPending(stream) // keeps the peak before this listener leaves
	c.session.account(now)
	c.session.left = now
	c.session.conns--
	if s.connected[stream]--; s.connected[stream] <= 0 {
		delete(s.connected, stream)
	}
}

// collect turns what happened since the last call into batches. final ends all
// sessions: the server stops.
func (s *Service) collect(final bool) []storage.ListenerBatch {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.o.Now()
	if hour := now.Truncate(time.Hour); hour != s.openedHour {
		s.openedHour = hour
		clear(s.opened)
	}
	for key, sess := range s.sessions {
		sess.account(now)
		p := s.streamPending(key.stream)
		if n := sess.sent.Swap(0); n > 0 {
			sess.total += n
			p.hour(sess.country, key.format, key.kbit).Bytes += n
		}
		if !sess.stored && !sess.refused && sess.listened >= minSession {
			if s.opened[sess.source] >= s.perAddress {
				sess.refused = true
			} else {
				s.opened[sess.source]++
				sess.stored = true
				p.opened = append(p.opened, storage.ListenerSession{
					ID: sess.id, Listener: key.listener[:], Country: sess.country,
					Format: key.format, Bitrate: key.kbit, Started: sess.started,
				})
				p.hour(sess.country, key.format, key.kbit).Sessions++
			}
		}
		if sess.stored {
			if seconds := int64(sess.unwritten / time.Second); seconds > 0 {
				p.hour(sess.country, key.format, key.kbit).Seconds += seconds
				sess.unwritten -= time.Duration(seconds) * time.Second
			}
		}
		if final || (sess.conns == 0 && now.Sub(sess.left) >= rejoin) {
			if sess.stored {
				end := sess.left
				if sess.conns > 0 {
					end = now
				}
				p.ended = append(p.ended, storage.ListenerEnd{ID: sess.id, At: end, Bytes: sess.total})
			}
			delete(s.sessions, key)
		}
	}

	var batches []storage.ListenerBatch
	for stream, p := range s.pending {
		if len(p.hours) == 0 && len(p.opened) == 0 && len(p.ended) == 0 && p.peak == 0 {
			continue
		}
		s.number++
		b := storage.ListenerBatch{Stream: stream, Number: s.number, At: s.since, Peak: p.peak, Opened: p.opened, Ended: p.ended}
		for _, h := range p.hours {
			b.Hours = append(b.Hours, *h)
		}
		batches = append(batches, b)
	}
	clear(s.pending)
	s.since = now
	return batches
}

// Flush writes what was collected.
func (s *Service) Flush(ctx context.Context) { s.flush(ctx, false) }

func (s *Service) flush(ctx context.Context, final bool) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.queue = append(s.queue, s.collect(final)...)
	if n := len(s.queue) - maxQueue; n > 0 {
		s.queue = s.queue[n:]
		s.o.Logger.Error(s.o.Lang.T(i18n.LogStatsLost), "batches", n)
	}
	ctx, cancel := context.WithTimeout(ctx, flushTimeout)
	defer cancel()
	now := s.o.Now()
	// Read every time, so nothing is ever deleted with a guessed retention.
	settings, err := s.o.Store.GetSettings(ctx)
	if err != nil {
		s.o.Logger.Error(s.o.Lang.T(i18n.LogStatsFailed), "error", err)
		return
	}
	s.limit(settings)
	retention := time.Duration(settings.ListenerRetentionDays) * 24 * time.Hour
	for len(s.queue) > 0 {
		b := s.queue[0]
		err := s.o.Store.InTx(ctx, func(q storage.Queries) error {
			return q.ApplyListenerBatch(ctx, b, retention)
		})
		if err != nil && !errors.Is(err, storage.ErrNotFound) {
			s.o.Logger.Error(s.o.Lang.T(i18n.LogStatsFailed), "error", err)
			return
		}
		s.queue = s.queue[1:]
		if err != nil {
			continue // the stream is gone
		}
		for _, d := range []dirty{s.days, s.months} {
			d.add(b.Stream, b.At)
			d.add(b.Stream, now)
			// A session is stored after some seconds, maybe past midnight.
			for _, o := range b.Opened {
				d.add(b.Stream, o.Started)
			}
		}
	}

	var failed error
	if final || now.Sub(s.daysCounted) >= daysEvery {
		s.daysCounted = now
		failed = s.count(ctx, s.days, storage.ListenerDay, 20*time.Hour)
	}
	// Months and the retention need less attention.
	if final || now.Sub(s.monthsCounted) >= monthsEvery {
		s.monthsCounted = now
		err := s.count(ctx, s.months, storage.ListenerMonth, 27*24*time.Hour)
		// Sessions are only deleted once they are counted.
		if err == nil && failed == nil {
			err = s.o.Store.PruneListenerSessions(ctx, now.Add(-retention))
		}
		failed = errors.Join(failed, err)
	}
	failed = errors.Join(failed, s.o.Store.SetStatsFlushed(ctx, now))
	if failed != nil {
		s.o.Logger.Error(s.o.Lang.T(i18n.LogStatsFailed), "error", failed)
	}
}

// count counts the listeners of every day or month in the spans; step is
// shorter than the period, so none is passed over. What fails stays.
func (s *Service) count(ctx context.Context, d dirty, period storage.ListenerPeriod, step time.Duration) error {
	for stream, sp := range d {
		var err error
		for at := sp.first; err == nil && at.Before(sp.last); at = at.Add(step) {
			err = s.o.Store.CountListeners(ctx, stream, period, at)
		}
		if err == nil {
			err = s.o.Store.CountListeners(ctx, stream, period, sp.last)
		}
		if err != nil {
			return err
		}
		delete(d, stream)
	}
	return nil
}
