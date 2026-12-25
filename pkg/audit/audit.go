// Package audit keeps the record of who changed what. A Recorder takes records without making the caller wait, sends them
// to a store in small batches, and tries again while the store does not answer. A record that cannot be kept is never
// dropped silently: it is written to the log, counted in a metric, and named in the next record that is stored.
package audit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

// What came of an action.
const (
	Succeeded = "succeeded"
	Failed    = "failed"
	Refused   = "refused"
)

// Who acted.
const (
	ActorUser   = "user"
	ActorToken  = "token"
	ActorSystem = "system"
)

// How the action reached Geass.
const (
	ChannelDashboard  = "dashboard"
	ChannelAPI        = "api"
	ChannelCLI        = "cli"
	ChannelMCP        = "mcp"
	ChannelDeployHook = "deploy-hook"
	ChannelGitHub     = "github"
)

// The actions the Recorder writes itself.
const (
	ActionLost    = "audit.records-lost"
	ActionRepeats = "audit.refusals-repeated"
)

// Record is one entry. It has no field for a value that somebody sent: only names, which the caller checks with Name.
type Record struct {
	ID   string    `json:"id"`
	Time time.Time `json:"time"`
	// Organization says whose log the record is in. The store takes it from the sender's credential, not from here.
	Organization string   `json:"organization,omitempty"`
	ActorType    string   `json:"actorType"`
	ActorID      string   `json:"actorId,omitempty"`
	Actor        string   `json:"actor,omitempty"`
	Channel      string   `json:"channel,omitempty"`
	Action       string   `json:"action"`
	TargetKind   string   `json:"targetKind,omitempty"`
	Target       string   `json:"target,omitempty"`
	Project      string   `json:"project,omitempty"`
	Environment  string   `json:"environment,omitempty"`
	Result       string   `json:"result"`
	Status       int      `json:"status,omitempty"`
	SourceIP     string   `json:"sourceIp,omitempty"`
	Fields       []string `json:"fields,omitempty"`
	Detail       string   `json:"detail,omitempty"`
}

// ResultOf is what an HTTP status says came of a request.
func ResultOf(status int) string {
	switch {
	case status == 403:
		return Refused
	case status >= 400:
		return Failed
	}
	return Succeeded
}

var (
	plainName = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._/@+-]{0,199}$`)
	// credentialLike is the start of every credential that Geass makes. One in the place of a name was pasted there.
	credentialLike = regexp.MustCompile(`(?i)(gs[wph]|gjt|gsenc1)[_:]`)
)

// Name is a name as a record may hold it, or "" for text that is no name or that looks like a credential.
func Name(name string) string {
	name = strings.TrimSpace(name)
	if !plainName.MatchString(name) || credentialLike.MatchString(name) {
		return ""
	}
	return name
}

// ErrRefused is a store that will not take a batch however often it is sent.
var ErrRefused = errors.New("the audit log refused the records")

// Store keeps an organization's records. Storing a record that it already has does nothing.
type Store interface {
	Append(ctx context.Context, organization string, records []Record) error
}

const (
	batchSize = 100
	// maxWaiting bounds the memory of a store that does not answer: at about 1 KB each, 5 MB.
	maxWaiting = 5000
	sendFor    = 10 * time.Second
	retryFirst = time.Second
	retryMost  = 30 * time.Second
	// refusalsAMinute is how many refusals of one caller are recorded one by one in a minute. The rest are counted in
	// one record, so that a caller who may do nothing cannot fill the log and push older records out.
	refusalsAMinute = 30
)

var (
	storedTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "geass_audit_records_stored_total", Help: "Audit records that were stored."})
	lost, waiting atomic.Int64
	lostTotal     = prometheus.NewCounterFunc(prometheus.CounterOpts{
		Name: "geass_audit_records_lost_total", Help: "Audit records that were not stored, and are only in the operator's log."},
		func() float64 { return float64(lost.Load()) })
	waitingNow = prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "geass_audit_records_waiting", Help: "Audit records that wait to be stored."},
		func() float64 { return float64(waiting.Load()) })
)

// Unstored is how many records of this process were not stored, and how many wait, for a process whose metrics are sent
// by hand.
func Unstored() (lostSoFar, waitingNow int64) { return lost.Load(), waiting.Load() }

func init() { metrics.Registry.MustRegister(storedTotal, lostTotal, waitingNow) }

// Recorder takes records and stores them in the background. The zero value with a Log and no Store writes every record to
// the log, which is what a cluster without a store has.
type Recorder struct {
	Store Store
	Log   logr.Logger
	// MaxWaiting and RetryFirst replace the defaults in tests.
	MaxWaiting int
	RetryFirst time.Duration

	mu       sync.Mutex
	waiting  []Record
	lost     map[string]int
	running  bool
	idle     chan struct{}
	wake     chan struct{}
	closing  bool
	refusals map[string]*refusals
}

type refusals struct {
	count, more int
	last        Record
}

// NewID is a record's identity. A batch that is sent twice is stored once because of it.
func NewID() string {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

// Add takes a record and returns at once.
func (r *Recorder) Add(record Record) {
	if record.ID == "" {
		record.ID = NewID()
	}
	if record.Time.IsZero() {
		record.Time = time.Now()
	}
	record.Time = record.Time.UTC()
	r.mu.Lock()
	defer r.mu.Unlock()
	if record.Result == Refused && r.repeatedLocked(record) {
		return
	}
	r.addLocked(record)
}

// repeatedLocked is whether a refusal is one of too many in this minute, which is counted and not recorded by itself.
func (r *Recorder) repeatedLocked(record Record) bool {
	key := record.Organization + "\x00" + record.ActorType + "\x00" + record.ActorID + "\x00" + record.Actor
	seen := r.refusals[key]
	if seen == nil {
		if r.refusals == nil {
			r.refusals = map[string]*refusals{}
		}
		seen = &refusals{}
		r.refusals[key] = seen
		time.AfterFunc(time.Minute, func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.endRefusalsLocked(key)
		})
	}
	seen.count++
	if seen.count <= refusalsAMinute {
		return false
	}
	seen.more++
	seen.last = record
	return true
}

func (r *Recorder) endRefusalsLocked(key string) {
	seen := r.refusals[key]
	delete(r.refusals, key)
	if seen == nil || seen.more == 0 {
		return
	}
	summary := seen.last
	summary.ID, summary.Action = NewID(), ActionRepeats
	summary.TargetKind, summary.Target, summary.Project, summary.Environment, summary.Fields = "", "", "", "", nil
	summary.Detail = fmt.Sprintf("%d more refusals in one minute", seen.more)
	r.addLocked(summary)
}

func (r *Recorder) addLocked(record Record) {
	if r.Store == nil {
		r.Log.Info("Audit record", "record", record)
		return
	}
	limit := r.MaxWaiting
	if limit == 0 {
		limit = maxWaiting
	}
	if r.closing {
		r.loseLocked("the process ended", []Record{record})
		return
	}
	if len(r.waiting) >= limit {
		r.loseLocked("too many records wait", []Record{record})
		return
	}
	r.waiting = append(r.waiting, record)
	waiting.Add(1)
	if !r.running {
		r.running, r.idle, r.wake = true, make(chan struct{}), make(chan struct{})
		go r.run(r.idle, r.wake)
	}
}

// loseLocked keeps records in the log, and counts them so that the store says later that they are missing.
func (r *Recorder) loseLocked(why string, records []Record) {
	if r.lost == nil {
		r.lost = map[string]int{}
	}
	for _, record := range records {
		r.lost[record.Organization]++
		lost.Add(1)
		r.Log.Error(errors.New(why), "Could not store an audit record", "record", record)
	}
}

func (r *Recorder) run(idle, wake chan struct{}) {
	defer close(idle)
	pause := r.RetryFirst
	if pause == 0 {
		pause = retryFirst
	}
	first := pause
	for {
		r.mu.Lock()
		if len(r.waiting) == 0 {
			r.running = false
			r.mu.Unlock()
			return
		}
		organization := r.waiting[0].Organization
		var batch []Record
		for _, record := range r.waiting {
			if record.Organization == organization && len(batch) < batchSize {
				batch = append(batch, record)
			}
		}
		if lost := r.lost[organization]; lost > 0 {
			batch = append(batch, Record{ID: NewID(), Time: time.Now().UTC(), Organization: organization, ActorType: ActorSystem,
				Actor: "Geass", Action: ActionLost, Result: Failed, Detail: fmt.Sprintf("%d records were not stored", lost)})
		}
		r.mu.Unlock()

		stored, refused, err := r.send(organization, batch)
		r.mu.Lock()
		r.settleLocked(organization, stored, refused)
		r.mu.Unlock()
		if err == nil {
			pause = first
			continue
		}
		r.Log.Error(err, "Could not store audit records; trying again", "waiting", len(batch))
		select {
		case <-time.After(pause):
		case <-wake:
			return
		}
		pause = min(pause*2, retryMost)
	}
}

// send stores a batch. One that the store refuses is sent one by one, so that a bad record does not hold up the others.
func (r *Recorder) send(organization string, batch []Record) (stored, refused []Record, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), sendFor)
	defer cancel()
	err = r.Store.Append(ctx, organization, batch)
	if err == nil {
		return batch, nil, nil
	}
	if !errors.Is(err, ErrRefused) {
		return nil, nil, err
	}
	if len(batch) == 1 {
		return nil, batch, nil
	}
	for i := range batch {
		s, f, err := r.send(organization, batch[i:i+1])
		stored, refused = append(stored, s...), append(refused, f...)
		if err != nil {
			return stored, refused, err
		}
	}
	return stored, refused, nil
}

func (r *Recorder) settleLocked(organization string, stored, refused []Record) {
	done := make(map[string]bool, len(stored)+len(refused))
	for _, record := range stored {
		done[record.ID] = true
		storedTotal.Inc()
		if record.Action == ActionLost {
			var said int
			_, _ = fmt.Sscanf(record.Detail, "%d", &said)
			if r.lost[organization] -= said; r.lost[organization] <= 0 {
				delete(r.lost, organization)
			}
		}
	}
	var gone []Record
	for _, record := range refused {
		done[record.ID] = true
		if record.Action != ActionLost {
			gone = append(gone, record)
		}
	}
	kept := r.waiting[:0]
	for _, record := range r.waiting {
		if done[record.ID] {
			waiting.Add(-1)
			continue
		}
		kept = append(kept, record)
	}
	clear(r.waiting[len(kept):])
	r.waiting = kept
	if len(gone) > 0 {
		r.loseLocked(ErrRefused.Error(), gone)
	}
}

// Close stores what waits, for at most d, and writes the rest to the log. A process calls it as it ends.
func (r *Recorder) Close(d time.Duration) {
	r.mu.Lock()
	for key := range r.refusals {
		r.endRefusalsLocked(key)
	}
	running, idle, wake := r.running, r.idle, r.wake
	r.mu.Unlock()
	if !running {
		return
	}
	select {
	case <-idle:
		return
	case <-time.After(d):
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return
	}
	r.closing = true
	close(wake)
	waiting.Add(-int64(len(r.waiting)))
	r.loseLocked("the process ended", r.waiting)
	r.waiting = nil
}
