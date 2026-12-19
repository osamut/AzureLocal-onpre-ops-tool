package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

type Job struct {
	ID       string    `json:"id"`
	Desc     string    `json:"desc"`
	Status   string    `json:"status"` // pending, running, done, failed
	Error    string    `json:"error,omitempty"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitempty"`
}

// Jobs runs operations asynchronously and keeps recent results.
type Jobs struct {
	mu   sync.Mutex
	jobs map[string]*Job
	max  int
	ord  []string
}

func NewJobs() *Jobs { return &Jobs{jobs: map[string]*Job{}, max: 200} }

// Submit starts fn in the background and returns the job id. onDone runs after fn finishes.
func (j *Jobs) Submit(desc string, fn func(context.Context) error, onDone func()) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	job := &Job{ID: id, Desc: desc, Status: "running", Started: time.Now()}
	j.mu.Lock()
	j.jobs[id] = job
	j.ord = append(j.ord, id)
	if len(j.ord) > j.max {
		delete(j.jobs, j.ord[0])
		j.ord = j.ord[1:]
	}
	j.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		err := fn(ctx)
		j.mu.Lock()
		job.Finished = time.Now()
		if err != nil {
			job.Status, job.Error = "failed", err.Error()
		} else {
			job.Status = "done"
		}
		j.mu.Unlock()
		if onDone != nil {
			onDone()
		}
	}()
	return id
}

func (j *Jobs) Get(id string) (Job, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	job, ok := j.jobs[id]
	if !ok {
		return Job{}, false
	}
	return *job, true
}
