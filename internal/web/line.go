package web

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	gone    = 10 * time.Second // a session that hasn't asked for this long has left: curl comes back after two
	reading = 2 * time.Minute  // what a session may need to read a message after it has been woken up
)

// line is where the sessions of an agent stand that wait for new conversations.
// If all of them woke up, the other side would get as many answers. So only the
// first one does, and that is the one that was asked last. It keeps its place
// while it waits and, once woken up, for as long as it may need to read the
// message. What is still unread then goes to the next one.
//
// Like the limits, the line is kept only in memory. When the server starts
// again, the sessions come back to it within seconds.
type line struct {
	now func() time.Time

	mu     sync.Mutex
	places map[uuid.UUID]map[int64]time.Time // by agent and the time a link was made: until when it keeps its place
}

func newLine(now func() time.Time) *line {
	return &line{now: now, places: map[uuid.UUID]map[int64]time.Time{}}
}

// wakes gives a link its place in the line and tells whether its session has to
// wake up now.
func (l *line) wakes(agent uuid.UUID, made time.Time, news bool) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	places := l.places[agent]
	if places == nil {
		places = map[int64]time.Time{}
		l.places[agent] = places
	}
	now, mine, first := l.now(), made.UnixMicro(), true
	for other, until := range places {
		switch {
		case !until.After(now):
			delete(places, other)
		case other > mine:
			first = false
		}
	}
	if first && news {
		places[mine] = now.Add(reading)
		return true
	}
	places[mine] = now.Add(gone)
	return false
}
