package points

import (
	"container/list"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
)

const cacheSize = 10000

type bars struct {
	items map[flow.Key]*list.Element
	order *list.List
}

type cached struct {
	key flow.Key
	bar marketdata.FlowBar
}

func newBars() *bars { return &bars{items: map[flow.Key]*list.Element{}, order: list.New()} }

func (b *bars) get(key flow.Key) (marketdata.FlowBar, bool) {
	item := b.items[key]
	if item == nil {
		return marketdata.FlowBar{}, false
	}
	return item.Value.(cached).bar, true
}

func (b *bars) put(key flow.Key, bar marketdata.FlowBar) {
	if item := b.items[key]; item != nil {
		item.Value = cached{key, bar}
		return
	}
	b.items[key] = b.order.PushBack(cached{key, bar})
	if len(b.items) > cacheSize {
		b.drop(b.order.Front().Value.(cached).key)
	}
}

func (b *bars) drop(key flow.Key) {
	if item := b.items[key]; item != nil {
		b.order.Remove(item)
		delete(b.items, key)
	}
}
