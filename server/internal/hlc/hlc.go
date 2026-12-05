// Package hlc implements a hybrid logical clock.
//
// A timestamp is rendered as "WWWWWWWWWWWWW:LLLL:node" (13-digit wall millis,
// 4-digit logical counter, node id). Fixed-width fields make plain string
// comparison equal to causal ordering, which lets the client (TypeScript),
// the WASM engine and the server compare timestamps the same way.
package hlc

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Timestamp struct {
	Wall    int64
	Logical int
	Node    string
}

func (t Timestamp) String() string {
	return fmt.Sprintf("%013d:%04d:%s", t.Wall, t.Logical, t.Node)
}

func Parse(s string) (Timestamp, error) {
	parts := strings.SplitN(s, ":", 3)
	if len(parts) != 3 {
		return Timestamp{}, fmt.Errorf("hlc: malformed timestamp %q", s)
	}
	wall, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return Timestamp{}, fmt.Errorf("hlc: bad wall in %q", s)
	}
	logical, err := strconv.Atoi(parts[1])
	if err != nil {
		return Timestamp{}, fmt.Errorf("hlc: bad logical in %q", s)
	}
	return Timestamp{Wall: wall, Logical: logical, Node: parts[2]}, nil
}

// Clock is safe for concurrent use.
type Clock struct {
	mu   sync.Mutex
	last Timestamp
	now  func() int64
}

func New(node string) *Clock {
	return NewWithSource(node, func() int64 { return time.Now().UnixMilli() })
}

// NewWithSource lets tests and the simulator inject a (skewed) physical clock.
func NewWithSource(node string, now func() int64) *Clock {
	return &Clock{last: Timestamp{Node: node}, now: now}
}

// Now returns a timestamp for a local event.
func (c *Clock) Now() Timestamp {
	c.mu.Lock()
	defer c.mu.Unlock()
	pt := c.now()
	if pt > c.last.Wall {
		c.last.Wall, c.last.Logical = pt, 0
	} else {
		c.last.Logical++
	}
	return c.last
}

// Update merges a timestamp received from another node, so the next local
// timestamp is guaranteed to sort after it.
func (c *Clock) Update(remote Timestamp) Timestamp {
	c.mu.Lock()
	defer c.mu.Unlock()
	pt := c.now()
	wall := max(pt, c.last.Wall, remote.Wall)
	switch {
	case wall == c.last.Wall && wall == remote.Wall:
		c.last.Logical = max(c.last.Logical, remote.Logical) + 1
	case wall == c.last.Wall:
		c.last.Logical++
	case wall == remote.Wall:
		c.last.Logical = remote.Logical + 1
	default:
		c.last.Logical = 0
	}
	c.last.Wall = wall
	return c.last
}

// UpdateString is Update for the wire format; malformed input is ignored.
func (c *Clock) UpdateString(s string) {
	if ts, err := Parse(s); err == nil {
		c.Update(ts)
	}
}
