package domain

import "time"

type RequestEvent struct {
	ID              int64         `json:"id"`
	RequestID       string        `json:"request_id"`
	ActorID         string        `json:"actor_id"`
	From            RequestStatus `json:"from"`
	To              RequestStatus `json:"to"`
	Reason          string        `json:"reason"`
	RequestIDHeader string        `json:"request_id_header"`
	CreatedAt       time.Time     `json:"created_at"`
}

type AuditRecord struct {
	ID         int64     `json:"id"`
	ActorID    string    `json:"actor_id"`
	ActorRole  Role      `json:"actor_role"`
	ObjectType string    `json:"object_type"`
	ObjectID   string    `json:"object_id"`
	Action     string    `json:"action"`
	Result     string    `json:"result"`
	RequestID  string    `json:"request_id"`
	Metadata   string    `json:"metadata"`
	CreatedAt  time.Time `json:"created_at"`
}

type JobKind string

const (
	JobNotify        JobKind = "notify"
	JobReschedule    JobKind = "reschedule"
	JobCompensate    JobKind = "compensate"
	JobHumanEscalate JobKind = "human_escalate"
)

type JobStatus string

const (
	JobPending   JobStatus = "pending"
	JobLeased    JobStatus = "leased"
	JobSucceeded JobStatus = "succeeded"
	JobDead      JobStatus = "dead"
)

type Job struct {
	ID             int64      `json:"id"`
	Kind           JobKind    `json:"kind"`
	AggregateID    string     `json:"aggregate_id"`
	IdempotencyKey string     `json:"idempotency_key"`
	Payload        string     `json:"payload"`
	Status         JobStatus  `json:"status"`
	Attempts       int        `json:"attempts"`
	MaxAttempts    int        `json:"max_attempts"`
	AvailableAt    time.Time  `json:"available_at"`
	LeaseOwner     string     `json:"lease_owner"`
	LeaseUntil     *time.Time `json:"lease_until,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func (j Job) RetryDelay() time.Duration {
	attempt := j.Attempts
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 8 {
		attempt = 8
	}
	return time.Duration(1<<(attempt-1)) * time.Second
}

func (j Job) Exhausted() bool {
	return j.Attempts >= j.MaxAttempts
}

type Page struct {
	Limit  int
	Offset int
	Sort   string
	Order  string
}

func (p Page) Normalize() Page {
	if p.Limit <= 0 {
		p.Limit = 25
	}
	if p.Limit > 100 {
		p.Limit = 100
	}
	if p.Offset < 0 {
		p.Offset = 0
	}
	if p.Sort == "" {
		p.Sort = "created_at"
	}
	if p.Order != "asc" {
		p.Order = "desc"
	}
	return p
}
