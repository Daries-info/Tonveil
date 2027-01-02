package api

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/stream"
)

// blocking keeps the given DJs out of every stream.
type blocking struct {
	idleRuntime
	blocks []stream.Block
}

func (r *blocking) Blocks(uuid.UUID) []stream.Block { return r.blocks }

func (r *blocking) Unblock(_, dj uuid.UUID) bool {
	for i, b := range r.blocks {
		if b.DJ == dj {
			r.blocks = append(r.blocks[:i], r.blocks[i+1:]...)
			return true
		}
	}
	return false
}

func TestDjBlocks(t *testing.T) {
	runtime := &blocking{}
	s := startServer(t, func(o *Options) { o.Runtime = runtime })
	admin := s.admin()
	path := "/streams/" + s.newStream(admin, "one").str("id") + "/dj/blocks"
	if items := s.must(200, "GET", path, admin, nil).items(); len(items) != 0 {
		t.Errorf("items %v", items)
	}

	dj := s.newDJ(admin, "anna")
	until := time.Now().Add(time.Hour)
	// The second account does not exist any more.
	runtime.blocks = []stream.Block{{DJ: uuid.MustParse(dj), Until: until}, {DJ: uuid.New(), Until: until}}
	items := s.must(200, "GET", path, admin, nil).items()
	if len(items) != 1 || items[0]["dj_id"] != dj || items[0]["until"] == nil {
		t.Errorf("items %v", items)
	}

	s.must(204, "DELETE", path+"/"+dj, admin, nil)
	if r := s.do("DELETE", path+"/"+dj, admin, nil); r.status != 404 || r.code() != codeNotFound {
		t.Errorf("second time: %d %s", r.status, r.raw)
	}
	s.must(404, "GET", "/streams/"+uuid.NewString()+"/dj/blocks", admin, nil)

	lifted := 0
	for _, entry := range s.must(200, "GET", "/audit", admin, nil).items() {
		if entry["action"] == "dj.unblock" {
			lifted++
		}
	}
	if lifted != 1 {
		t.Errorf("%d entries in the change log", lifted)
	}
}
