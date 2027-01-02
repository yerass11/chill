package queue

import (
	"slices"
	"time"
)

// A command in the background shouldn't stop its agent while it waits. The
// agent is asked to start it again with "chill wait <ticket>" in front: then
// the command waits by itself. The ticket keeps its place in line.

// TicketTTL is how long a ticket waits to be used.
const TicketTTL = 10 * time.Minute

// Ask gives a command a ticket, numbered e.ID.
func Ask(s *State, e Entry, now time.Time) {
	e.Since = now
	s.Tickets = append(s.Tickets, e)
}

// Asked reports whether this agent was already asked to start this command
// again. Then it did so without the ticket, and asking once more won't help.
func Asked(s *State, owner int, label string) bool {
	return slices.ContainsFunc(s.Tickets, func(e Entry) bool { return e.Owner == owner && e.Label == label })
}

// Claim takes a ticket back.
func Claim(s *State, id int) (Entry, bool) {
	i := slices.IndexFunc(s.Tickets, func(e Entry) bool { return e.ID == id })
	if i < 0 {
		return Entry{}, false
	}
	e := s.Tickets[i]
	s.Tickets = slices.Delete(s.Tickets, i, i+1)
	return e, true
}
