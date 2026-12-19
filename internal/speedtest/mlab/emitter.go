package mlab

import (
	"sync"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

type emission struct {
	eventType string
	phase     string
	data      any
	progress  string
	args      []any
	droppable bool
}

// eventEmitter moves formatting and writes off the unbuffered NDT7 drain path.
// Measurement/progress entries are dropped when 256 writes are pending so a slow
// consumer cannot stall or grow memory without bound; lifecycle events are retained.
type eventEmitter struct {
	writer  *output.Writer
	enabled bool
	mu      sync.Mutex
	cond    *sync.Cond
	queue   []emission
	head    int
	closed  bool
	done    chan struct{}
	err     error
}

func newEventEmitter(writer *output.Writer, progress bool) *eventEmitter {
	emitter := &eventEmitter{writer: writer, enabled: progress, done: make(chan struct{})}
	emitter.cond = sync.NewCond(&emitter.mu)
	go emitter.run()
	return emitter
}

func (e *eventEmitter) pendingLen() int {
	return len(e.queue) - e.head
}

func (e *eventEmitter) event(eventType, phase string, data any) {
	e.enqueue(emission{eventType: eventType, phase: phase, data: data})
}

func (e *eventEmitter) measurement(eventType, phase string, data any) {
	e.enqueue(emission{eventType: eventType, phase: phase, data: data, droppable: true})
}

func (e *eventEmitter) progressf(format string, args ...any) {
	if !e.enabled || e.writer.Format != output.Human {
		return
	}
	e.enqueue(emission{progress: format, args: args, droppable: true})
}

func (e *eventEmitter) enqueue(item emission) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || (item.droppable && e.pendingLen() >= 256) {
		return
	}
	if e.head > 0 && e.head >= len(e.queue)/2 && e.head >= 64 {
		remaining := copy(e.queue, e.queue[e.head:])
		clear(e.queue[remaining:])
		e.queue = e.queue[:remaining]
		e.head = 0
	}
	e.queue = append(e.queue, item)
	e.cond.Signal()
}

func (e *eventEmitter) run() {
	defer close(e.done)
	for {
		e.mu.Lock()
		for e.pendingLen() == 0 && !e.closed {
			e.cond.Wait()
		}
		if e.pendingLen() == 0 && e.closed {
			e.mu.Unlock()
			return
		}
		item := e.queue[e.head]
		e.queue[e.head] = emission{}
		e.head++
		if e.head == len(e.queue) {
			e.head = 0
			e.queue = e.queue[:0]
		}
		e.mu.Unlock()

		var err error
		if item.eventType != "" {
			err = e.writer.Event(item.eventType, item.phase, item.data)
		} else if item.progress != "" {
			err = e.writer.Progress(item.progress, item.args...)
		}
		if err != nil {
			e.mu.Lock()
			if e.err == nil {
				e.err = err
			}
			e.mu.Unlock()
		}
	}
}

func (e *eventEmitter) close() error {
	e.mu.Lock()
	e.closed = true
	e.cond.Signal()
	e.mu.Unlock()
	<-e.done
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.err
}
