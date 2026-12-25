package audit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"
	"github.com/stretchr/testify/require"
)

type memory struct {
	mu      sync.Mutex
	records []Record
	fail    func(batch []Record) error
	calls   int
}

func (m *memory) Append(_ context.Context, organization string, records []Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	if m.fail != nil {
		if err := m.fail(records); err != nil {
			return err
		}
	}
	for _, record := range records {
		if record.Organization != organization {
			return fmt.Errorf("a record of %q in the batch of %q", record.Organization, organization)
		}
		m.records = append(m.records, record)
	}
	return nil
}

func (m *memory) set(fail func([]Record) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fail = fail
}

func (m *memory) actions() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.records))
	for _, record := range m.records {
		out = append(out, record.Action)
	}
	return out
}

func record(org, action string) Record {
	return Record{Organization: org, ActorType: ActorUser, ActorID: "u1", Action: action, Result: Succeeded}
}

func logTo(lines *strings.Builder, mu *sync.Mutex) logr.Logger {
	return funcr.New(func(prefix, args string) {
		mu.Lock()
		defer mu.Unlock()
		lines.WriteString(args + "\n")
	}, funcr.Options{})
}

func TestRecordsAreStoredForTheirOwnOrganization(t *testing.T) {
	store := &memory{}
	r := &Recorder{Store: store, Log: logr.Discard()}
	for i := range 250 {
		r.Add(record([]string{"a", "b"}[i%2], "apps.deploy"))
	}
	r.Close(5 * time.Second)
	require.Len(t, store.records, 250)
}

func TestAddDoesNotWaitForASlowStoreAndAnOutageLosesNothing(t *testing.T) {
	store := &memory{}
	store.set(func([]Record) error { return errors.New("down") })
	r := &Recorder{Store: store, Log: logr.Discard(), RetryFirst: 5 * time.Millisecond}
	started := time.Now()
	for range 20 {
		r.Add(record("a", "apps.deploy"))
	}
	require.Less(t, time.Since(started), time.Second)
	time.Sleep(20 * time.Millisecond)
	store.set(nil)
	r.Close(5 * time.Second)
	require.Len(t, store.records, 20, "each once")
}

func TestLostRecordsAreInTheLogAndCountedInTheNextRecord(t *testing.T) {
	var lines strings.Builder
	var mu sync.Mutex
	store := &memory{}
	store.set(func([]Record) error { return errors.New("down") })
	r := &Recorder{Store: store, Log: logTo(&lines, &mu), RetryFirst: 5 * time.Millisecond, MaxWaiting: 2}
	for _, action := range []string{"one", "two", "three", "four"} {
		r.Add(record("a", action))
	}
	store.set(nil)
	r.Close(5 * time.Second)
	require.ElementsMatch(t, []string{"one", "two", ActionLost}, store.actions())
	require.Equal(t, "2 records were not stored", store.records[2].Detail)
	mu.Lock()
	defer mu.Unlock()
	require.Contains(t, lines.String(), `"three"`)
	require.Contains(t, lines.String(), `"four"`)
}

func TestAProcessThatEndsWritesWhatWaitsToTheLog(t *testing.T) {
	var lines strings.Builder
	var mu sync.Mutex
	store := &memory{}
	store.set(func([]Record) error { return errors.New("down") })
	r := &Recorder{Store: store, Log: logTo(&lines, &mu), RetryFirst: time.Hour}
	r.Add(record("a", "left-behind"))
	r.Close(30 * time.Millisecond)
	r.Add(record("a", "after-the-end"))
	mu.Lock()
	defer mu.Unlock()
	require.Contains(t, lines.String(), "left-behind")
	require.Contains(t, lines.String(), "after-the-end")
}

func TestARecordTheStoreRefusesDoesNotHoldUpTheOthers(t *testing.T) {
	store := &memory{}
	store.set(func(batch []Record) error {
		for _, record := range batch {
			if record.Action == "bad" {
				return ErrRefused
			}
		}
		return nil
	})
	r := &Recorder{Store: store, Log: logr.Discard(), RetryFirst: time.Millisecond}
	r.mu.Lock() // so that all three are in one batch
	for _, action := range []string{"one", "bad", "two"} {
		next := record("a", action)
		next.ID = NewID()
		r.addLocked(next)
	}
	r.mu.Unlock()
	r.Close(5 * time.Second)
	require.Subset(t, store.actions(), []string{"one", "two"})
	require.NotContains(t, store.actions(), "bad")
}

func TestManyRefusalsOfOneCallerBecomeACount(t *testing.T) {
	store := &memory{}
	r := &Recorder{Store: store, Log: logr.Discard()}
	for range refusalsAMinute + 12 {
		refused := record("a", "apps.deploy")
		refused.Result = Refused
		r.Add(refused)
	}
	r.Close(5 * time.Second)
	require.Len(t, store.records, refusalsAMinute+1)
	last := store.records[len(store.records)-1]
	require.Equal(t, ActionRepeats, last.Action)
	require.Equal(t, "12 more refusals in one minute", last.Detail)
	require.Equal(t, "u1", last.ActorID)
}

func TestNamesThatAreNotNamesAreLeftOut(t *testing.T) {
	for _, name := range []string{"web", "CI deploy", "ada@acme.dev", "org-1/team", "Café 2"} {
		require.Equal(t, name, Name(name))
	}
	for _, name := range []string{"", "gsw_abc123_secret", "x gsp_abc", "gjt_abcdef", "gsenc1:AAAA", "postgres://u:p@h/db", "a\nb", "=1+1", strings.Repeat("a", 300)} {
		require.Empty(t, Name(name), name)
	}
}
