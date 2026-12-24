package outbox

import (
	"container/list"
	"crypto/sha256"
	"sync"
)

const digestsKept = 10000

type digest = [sha256.Size]byte

type digests struct {
	mu    sync.Mutex
	known map[int64]*list.Element
	order list.List
}

type shown struct {
	id   int64
	html digest
}

func (d *digests) is(id int64, html digest) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.known[id]
	return ok && entry.Value == shown{id, html}
}

func (d *digests) keep(id int64, html digest) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.drop(id)
	if d.known == nil {
		d.known = map[int64]*list.Element{}
	}
	d.known[id] = d.order.PushBack(shown{id, html})
	if len(d.known) > digestsKept {
		if oldest, ok := d.order.Front().Value.(shown); ok {
			d.drop(oldest.id)
		}
	}
}

func (d *digests) forget(id int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.drop(id)
}

func (d *digests) drop(id int64) {
	if entry, ok := d.known[id]; ok {
		d.order.Remove(entry)
		delete(d.known, id)
	}
}
