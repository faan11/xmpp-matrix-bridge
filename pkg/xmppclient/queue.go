package xmppclient

import "sync"

// queue is an unbounded FIFO between the session's read loop and the handler
// goroutine. It must not block the read loop: a handler waiting for an IQ
// response needs the read loop to keep reading.
type queue struct {
	lock   sync.Mutex
	cond   *sync.Cond
	items  []any
	closed bool
}

func newQueue() *queue {
	q := &queue{}
	q.cond = sync.NewCond(&q.lock)
	return q
}

func (q *queue) push(item any) {
	q.lock.Lock()
	defer q.lock.Unlock()
	if q.closed {
		return
	}
	q.items = append(q.items, item)
	q.cond.Signal()
}

// pop waits for an item. It returns false once the queue is closed and drained.
func (q *queue) pop() (any, bool) {
	q.lock.Lock()
	defer q.lock.Unlock()
	for len(q.items) == 0 && !q.closed {
		q.cond.Wait()
	}
	if len(q.items) == 0 {
		return nil, false
	}
	item := q.items[0]
	q.items[0] = nil
	q.items = q.items[1:]
	return item, true
}

func (q *queue) close() {
	q.lock.Lock()
	defer q.lock.Unlock()
	q.closed = true
	q.cond.Broadcast()
}
