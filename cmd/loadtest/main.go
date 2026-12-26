// Command loadtest connects many listeners to running streams and reports how
// well they are served.
//
//	loadtest -url http://host:8001 -listeners 2000 -duration 60s
//
// The server limits connections per address (max_listeners_per_ip). Raise that
// setting for a test, or spread the listeners over local source addresses with
// -sources when the server runs on the same machine.
package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type config struct {
	urls      []*url.URL
	variants  []variant
	listeners int
	rate      int
	duration  time.Duration
	// sources spreads connections over 127.0.0.1 .. 127.0.0.n.
	sources  int
	insecure bool
	// pid of the server, to report its processor time and memory.
	pid int
}

type variant struct {
	format string
	kbit   int
}

func (v variant) String() string { return v.format + ":" + strconv.Itoa(v.kbit) }

// result describes one listener.
type result struct {
	variant variant
	err     error
	// firstByte is the time from connecting to the first audio.
	firstByte time.Duration
	bytes     int64
	listened  time.Duration
	// stall is the longest time without data.
	stall time.Duration
}

// stallLimit is the longest pause a player with a small buffer survives.
const stallLimit = 2 * time.Second

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := parse(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	before, measured := usage(cfg.pid)
	start := time.Now()
	results := run(ctx, cfg)
	report(os.Stdout, results)
	if after, ok := usage(cfg.pid); ok && measured {
		cores := (after.cpu - before.cpu).Seconds() / time.Since(start).Seconds()
		fmt.Printf("server: %.2f cores on average, %d MB memory\n", cores, after.rss/1024/1024)
	}
	for _, r := range results {
		if r.err != nil {
			os.Exit(1)
		}
	}
}

func parse(args []string) (config, error) {
	flags := flag.NewFlagSet("loadtest", flag.ContinueOnError)
	urls := flags.String("url", "", "listener address of a stream, several separated by commas")
	variants := flags.String("variants", "mp3:128", "format:bitrate, several separated by commas")
	c := config{}
	flags.IntVar(&c.listeners, "listeners", 100, "number of listeners")
	flags.IntVar(&c.rate, "rate", 100, "new connections per second")
	flags.DurationVar(&c.duration, "duration", 30*time.Second, "time to listen after the last connection")
	flags.IntVar(&c.sources, "sources", 1, "local source addresses 127.0.0.1-n, for a local server")
	flags.BoolVar(&c.insecure, "insecure", false, "accept any certificate")
	flags.IntVar(&c.pid, "pid", 0, "process id of a local server, to report its load")
	if err := flags.Parse(args); err != nil {
		return c, err
	}
	for _, raw := range strings.Split(*urls, ",") {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Port() == "" {
			return c, fmt.Errorf("-url needs http(s)://host:port, got %q", raw)
		}
		c.urls = append(c.urls, u)
	}
	for _, raw := range strings.Split(*variants, ",") {
		format, rate, ok := strings.Cut(strings.TrimSpace(raw), ":")
		kbit, err := strconv.Atoi(rate)
		if !ok || err != nil || format == "" || kbit <= 0 {
			return c, fmt.Errorf("-variants needs format:bitrate, got %q", raw)
		}
		c.variants = append(c.variants, variant{format, kbit})
	}
	if c.listeners < 1 || c.rate < 1 || c.duration <= 0 || c.sources < 1 || c.sources > 250 {
		return c, errors.New("-listeners, -rate and -duration must be positive, -sources 1-250")
	}
	return c, nil
}

// run connects the listeners at the given rate and listens until the duration
// after the last connection has passed.
func run(ctx context.Context, c config) []result {
	ramp := time.Duration(c.listeners) * time.Second / time.Duration(c.rate)
	ctx, cancel := context.WithTimeout(ctx, ramp+c.duration)
	defer cancel()
	results := make([]result, c.listeners)
	var wg sync.WaitGroup
	ticker := time.NewTicker(time.Second / time.Duration(c.rate))
	defer ticker.Stop()
	started := 0
	for started < c.listeners && ctx.Err() == nil {
		i := started
		v := c.variants[i%len(c.variants)]
		u := c.urls[i/len(c.variants)%len(c.urls)]
		wg.Go(func() { results[i] = listen(ctx, c, u, v, i) })
		started++
		select {
		case <-ticker.C:
		case <-ctx.Done():
		}
	}
	wg.Wait()
	return results[:started]
}

// listen is one listener until ctx ends.
func listen(ctx context.Context, c config, u *url.URL, v variant, i int) (r result) {
	r.variant = v
	start := time.Now()
	dialer := net.Dialer{Timeout: 10 * time.Second}
	if c.sources > 1 {
		dialer.LocalAddr = &net.TCPAddr{IP: net.IPv4(127, 0, 0, byte(1+i%c.sources))}
	}
	conn, err := dialer.DialContext(ctx, "tcp", u.Host)
	if err != nil {
		r.err = unlessDone(ctx, err)
		return r
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if u.Scheme == "https" {
		conn = tls.Client(conn, &tls.Config{ServerName: u.Hostname(), InsecureSkipVerify: c.insecure})
	}
	_, err = fmt.Fprintf(conn, "GET /stream?format=%s&bitrate=%d HTTP/1.1\r\nHost: %s\r\nUser-Agent: loadtest/%d\r\n\r\n",
		url.QueryEscape(v.format), v.kbit, u.Host, i)
	if err != nil {
		r.err = unlessDone(ctx, err)
		return r
	}
	reader := bufio.NewReaderSize(conn, 4096)
	if err := readHeader(reader); err != nil {
		r.err = unlessDone(ctx, err)
		return r
	}
	buf := make([]byte, 4096)
	var first, last time.Time
	for {
		n, err := reader.Read(buf)
		now := time.Now()
		if n > 0 {
			if first.IsZero() {
				first, r.firstByte = now, now.Sub(start)
			} else {
				r.stall = max(r.stall, now.Sub(last))
			}
			last = now
			r.bytes += int64(n)
		}
		if err != nil {
			if !first.IsZero() {
				r.listened = now.Sub(first)
				r.stall = max(r.stall, now.Sub(last))
			}
			// The server ending a stream is a failure too.
			r.err = unlessDone(ctx, fmt.Errorf("connection ended: %w", err))
			return r
		}
	}
}

// unlessDone drops errors that only say that the test is over.
func unlessDone(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func readHeader(r *bufio.Reader) error {
	status, err := r.ReadString('\n')
	if err != nil {
		return err
	}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return err
		}
		if strings.TrimSpace(line) == "" {
			break
		}
	}
	if fields := strings.Fields(status); len(fields) < 2 || fields[1] != "200" {
		return fmt.Errorf("status %q", strings.TrimSpace(status))
	}
	return nil
}

func report(w io.Writer, results []result) {
	failed := map[string]int{}
	byVariant := map[string][]result{}
	served := 0
	for _, r := range results {
		if r.err != nil {
			failed[r.err.Error()]++
		}
		if r.bytes > 0 {
			served++
			byVariant[r.variant.String()] = append(byVariant[r.variant.String()], r)
		}
	}
	fmt.Fprintf(w, "listeners: %d started, %d got audio\n", len(results), served)
	names := make([]string, 0, len(byVariant))
	for name := range byVariant {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		list := byVariant[name]
		var first, stalls []time.Duration
		var rates []float64
		stalled := 0
		for _, r := range list {
			first = append(first, r.firstByte)
			stalls = append(stalls, r.stall)
			if r.stall > stallLimit {
				stalled++
			}
			// The first seconds contain the audio that is sent at once.
			if r.listened >= 5*time.Second {
				rates = append(rates, float64(r.bytes)*8/r.listened.Seconds()/1000)
			}
		}
		slices.Sort(first)
		slices.Sort(stalls)
		slices.Sort(rates)
		fmt.Fprintf(w, "%s: %d listeners, first audio median %v / 99%% %v, longest pause median %v / 99%% %v, %d paused over %v",
			name, len(list), round(percentile(first, 50)), round(percentile(first, 99)),
			round(percentile(stalls, 50)), round(percentile(stalls, 99)), stalled, stallLimit)
		if len(rates) > 0 {
			fmt.Fprintf(w, ", kbit/s slowest %.0f / median %.0f", rates[0], percentile(rates, 50))
		}
		fmt.Fprintln(w)
	}
	messages := make([]string, 0, len(failed))
	for message := range failed {
		messages = append(messages, message)
	}
	slices.Sort(messages)
	for _, message := range messages {
		fmt.Fprintf(w, "failed %d: %s\n", failed[message], message)
	}
}

func round(d time.Duration) time.Duration { return d.Round(time.Millisecond) }

// percentile of a sorted list.
func percentile[T any](sorted []T, p int) T {
	var zero T
	if len(sorted) == 0 {
		return zero
	}
	return sorted[min(len(sorted)-1, len(sorted)*p/100)]
}

type load struct {
	cpu time.Duration
	rss int64
}

// usage reads processor time and memory of a Linux process.
func usage(pid int) (load, bool) {
	if pid <= 0 {
		return load{}, false
	}
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return load{}, false
	}
	// The command name may contain spaces; the fields follow its bracket.
	_, rest, _ := strings.Cut(string(stat), ") ")
	fields := strings.Fields(rest)
	if len(fields) < 22 {
		return load{}, false
	}
	user, _ := strconv.ParseInt(fields[11], 10, 64)
	system, _ := strconv.ParseInt(fields[12], 10, 64)
	pages, _ := strconv.ParseInt(fields[21], 10, 64)
	// Linux counts in ticks of 1/100 s for user space.
	return load{cpu: time.Duration(user+system) * 10 * time.Millisecond, rss: pages * int64(os.Getpagesize())}, true
}
