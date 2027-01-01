package extproc

import (
	"container/list"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/andreaseri/gatewright/sdk/internal/logline"
	"github.com/andreaseri/gatewright/sdk/policylog"
)

// configKey is the gRPC metadata with the document of the instance (spec 003,
// Custom policies).
const configKey = "x-gwr-config"

// config is a document of an instance with what the policy made of it.
type config struct {
	doc      policylog.Document
	instance Instance
	report   bool // mode report: a violation passes
	timeout  time.Duration
	// failure says why the instance cannot check, "" if it can. Its text
	// holds no value of the document.
	failure string
	// log writes the lines of the instance, filtered by its level.
	log *logline.Log
	// document is the path of the instance's document below FilesDir, dir
	// its @<digest> directory and name the path inside it; empty for none.
	document, dir, name string
}

// configs keeps the documents by their hash, so that each is read once
// (spec 010, Library for local services). A route that changes leaves its
// old document behind, so the cache keeps only the most recently used.
type configs struct {
	configure Configure
	limit     int
	// newLog returns the log of an instance with this context.
	newLog func(policylog.Context) *logline.Log

	mu    sync.Mutex
	byKey map[[sha256.Size]byte]*list.Element
	order *list.List // of *entry, the most recently used first
}

type entry struct {
	key  [sha256.Size]byte
	once sync.Once
	c    *config // nil for a document that is not one of gwr
}

func newConfigs(configure Configure, limit int, newLog func(policylog.Context) *logline.Log) *configs {
	return &configs{configure: configure, limit: limit, newLog: newLog, byKey: map[[sha256.Size]byte]*list.Element{}, order: list.New()}
}

// get returns the config of a document, nil for one that is not one of gwr.
// The first use reads it, once, also if several requests arrive with it at
// the same time.
func (cs *configs) get(raw string) *config {
	key := sha256.Sum256([]byte(raw))
	cs.mu.Lock()
	el, ok := cs.byKey[key]
	if ok {
		cs.order.MoveToFront(el)
	} else {
		el = cs.order.PushFront(&entry{key: key})
		cs.byKey[key] = el
		for cs.order.Len() > cs.limit {
			last := cs.order.Back()
			delete(cs.byKey, last.Value.(*entry).key)
			cs.order.Remove(last)
		}
	}
	e := el.Value.(*entry)
	cs.mu.Unlock()
	e.once.Do(func() { e.c = read(raw, cs.configure, cs.newLog) })
	return e.c
}

// read parses a document and configures the policy with it. It writes
// config_loaded or config_failed, and nothing for a document that is not
// one of gwr: Envoy's line policy_failed shows that (spec 010, Logs and
// metrics).
func read(raw string, configure Configure, newLog func(policylog.Context) *logline.Log) *config {
	c := &config{}
	if json.Unmarshal([]byte(raw), &c.doc) != nil || !c.doc.Context.LogLevel.Valid() ||
		c.doc.Context.TimeoutMs <= 0 || (c.doc.Context.OnFailure != "deny" && c.doc.Context.OnFailure != "allow") {
		return nil // the error could name a value
	}
	c.timeout = time.Duration(c.doc.Context.TimeoutMs) * time.Millisecond
	switch {
	case !slices.Equal(c.doc.Context.Directions, []string{"request"}):
		c.failure = "the library acts on requests only"
	case len(c.doc.Config) == 0:
		c.failure = "the document has no config"
	default:
		c.failure = configureSafely(c, configure)
	}
	c.log = newLog(c.doc.Context)
	if c.failure != "" {
		c.log.Event(policylog.Error, "config_failed", c.failure, nil)
	} else {
		c.log.Event(policylog.Debug, "config_loaded", "", nil)
	}
	return c
}

// configureSafely calls the policy and turns a panic into a failure.
func configureSafely(c *config, configure Configure) (failure string) {
	defer func() {
		if r := recover(); r != nil {
			c.instance, c.report, failure = nil, false, logline.Crash(r)
		}
	}()
	instance, err := configure(&c.doc)
	switch {
	case err != nil:
		return fmt.Sprintf("invalid configuration: %v", err)
	case instance == nil:
		return "the policy gave no instance"
	}
	c.instance, c.report = instance, instance.Report()
	if w, ok := instance.(WithDocument); ok {
		p := w.DocumentPath()
		dir, name, ok := splitPath(p)
		if !ok {
			c.instance, c.report = nil, false
			return "the path of the document has another form than " + FilesDir + "<group-path>/@<digest>/<path>"
		}
		c.document, c.dir, c.name = strings.TrimPrefix(p, FilesDir), dir, name
	}
	return ""
}
