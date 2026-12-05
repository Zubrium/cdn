package sqlite

import (
	"context"
	"errors"
	"sync"
)

type invalidationBus struct {
	mu          sync.Mutex
	nextID      uint64
	subscribers map[uint64]chan string
}

func (d *Database) SubscribeInvalidations(ctx context.Context, buffer int) (<-chan string, func(), error) {
	if d == nil || ctx == nil || buffer < 1 {
		return nil, nil, errors.New("invalid SQLite invalidation subscription")
	}
	channel := make(chan string, buffer)
	d.bus.mu.Lock()
	if d.bus.subscribers == nil {
		d.bus.subscribers = make(map[uint64]chan string)
	}
	d.bus.nextID++
	id := d.bus.nextID
	d.bus.subscribers[id] = channel
	d.bus.mu.Unlock()
	var once sync.Once
	done := make(chan struct{})
	cancel := func() {
		once.Do(func() {
			close(done)
			d.bus.mu.Lock()
			if ch, ok := d.bus.subscribers[id]; ok {
				delete(d.bus.subscribers, id)
				close(ch)
			}
			d.bus.mu.Unlock()
		})
	}
	go func() {
		select {
		case <-ctx.Done():
			cancel()
		case <-done:
		}
	}()
	return channel, cancel, nil
}

func (d *Database) publish(payloads []string) {
	if d == nil {
		return
	}
	d.bus.mu.Lock()
	defer d.bus.mu.Unlock()
	for _, payload := range payloads {
		for _, channel := range d.bus.subscribers {
			select {
			case channel <- payload:
			default:
				for len(channel) > 0 {
					<-channel
				}
				channel <- "*"
			}
		}
	}
}
