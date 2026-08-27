package execution

import (
	"context"
	"sync"

	"github.com/11DingKing/caremesh-dispatch/internal/domain"
)

// Coordinator owns the lifetime of downstream device actions for active requests.
type Coordinator struct {
	root      context.Context
	mu        sync.Mutex
	active    map[string]run
	watchOnce sync.Once
}

type run struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
}

func NewCoordinator(root context.Context) *Coordinator {
	if root == nil {
		root = context.Background()
	}
	return &Coordinator{root: root, active: make(map[string]run)}
}

func (c *Coordinator) watchRootCancellation() {
	c.watchOnce.Do(func() {
		active := c.snapshot()
		context.AfterFunc(c.root, func() {
			cause := context.Cause(c.root)
			for _, current := range active {
				current.cancel(cause)
			}
		})
	})
}

func (c *Coordinator) snapshot() []run {
	c.mu.Lock()
	defer c.mu.Unlock()
	result := make([]run, 0, len(c.active))
	for _, current := range c.active {
		result = append(result, current)
	}
	return result
}

func (c *Coordinator) Begin(requestID string) (context.Context, func(), error) {
	if requestID == "" {
		return nil, nil, &domain.FieldError{Field: "request_id", Message: "is required"}
	}
	c.mu.Lock()
	if _, exists := c.active[requestID]; exists {
		c.mu.Unlock()
		return nil, nil, &domain.ConflictError{Resource: requestID, Reason: "execution already active"}
	}
	ctx, cancel := context.WithCancelCause(context.WithoutCancel(c.root))
	c.active[requestID] = run{ctx: ctx, cancel: cancel}
	c.mu.Unlock()
	c.watchRootCancellation()
	release := func() {
		c.mu.Lock()
		active, exists := c.active[requestID]
		if exists {
			delete(c.active, requestID)
		}
		c.mu.Unlock()
		if exists {
			active.cancel(context.Canceled)
		}
	}
	return ctx, release, nil
}

func (c *Coordinator) Cancel(requestID string, cause error) bool {
	if cause == nil {
		cause = domain.ErrConflict
	}
	c.mu.Lock()
	active, exists := c.active[requestID]
	if exists {
		delete(c.active, requestID)
	}
	c.mu.Unlock()
	if exists {
		active.cancel(cause)
	}
	return exists
}

func (c *Coordinator) Context(requestID string) (context.Context, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	active, exists := c.active[requestID]
	if !exists {
		return nil, false
	}
	return active.ctx, true
}

func (c *Coordinator) Active(requestID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.active[requestID]
	return ok
}
func (c *Coordinator) Count() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.active) }
