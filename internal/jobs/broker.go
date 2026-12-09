package jobs

import (
	"sync"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// Broker fans out job updates to subscribers of a single job.
// Slow subscribers miss intermediate updates but always get the latest one,
// because each channel holds one pending value that is replaced.
type Broker struct {
	mu   sync.Mutex
	subs map[string]map[*Subscription]struct{}
}

type Subscription struct {
	C     chan domain.Job
	jobID string
	b     *Broker
}

func NewBroker() *Broker { return &Broker{subs: map[string]map[*Subscription]struct{}{}} }

func (b *Broker) Subscribe(jobID string) *Subscription {
	s := &Subscription{C: make(chan domain.Job, 1), jobID: jobID, b: b}
	b.mu.Lock()
	if b.subs[jobID] == nil {
		b.subs[jobID] = map[*Subscription]struct{}{}
	}
	b.subs[jobID][s] = struct{}{}
	b.mu.Unlock()
	return s
}

func (s *Subscription) Close() {
	s.b.mu.Lock()
	delete(s.b.subs[s.jobID], s)
	if len(s.b.subs[s.jobID]) == 0 {
		delete(s.b.subs, s.jobID)
	}
	s.b.mu.Unlock()
}

func (b *Broker) Publish(job domain.Job) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for s := range b.subs[job.ID] {
		select {
		case <-s.C: // drop the stale pending update
		default:
		}
		s.C <- job
	}
}
