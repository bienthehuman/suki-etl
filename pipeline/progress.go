package pipeline

import "sync"

// batch is a run of movements in ID order. Once it and every batch before it
// are saved, everything up to through is, apart from the gaps that are saved
// with it. A batch that only settles gaps has no through.
type batch struct {
	number    int
	movements []movement
	through   int64

	opened, filled, abandoned []gap
}

// progress works out how far the checkpoint may move while workers finish
// batches in any order.
type progress struct {
	mu       sync.Mutex
	begun    int
	next     int
	through  int64
	finished map[int]int64
}

func newProgress() *progress {
	return &progress{finished: map[int]int64{}}
}

func (p *progress) begin() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	number := p.begun
	p.begun++

	return number
}

// finish marks b as saved. It returns the new checkpoint, and whether the
// checkpoint moved.
func (p *progress) finish(b batch) (checkpoint int64, moved bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.finished[b.number] = b.through
	for {
		through, ok := p.finished[p.next]
		if !ok {
			return p.through, moved
		}
		delete(p.finished, p.next)
		p.next++
		if through > p.through {
			p.through, moved = through, true
		}
	}
}
