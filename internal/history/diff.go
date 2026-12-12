package history

import (
	"maps"
	"reflect"
	"slices"

	"github.com/nrynss/ripple/internal/policy"
)

// Clause keeps every occurrence because a single passage can support
// multiple predicates. The complete trees remain in the candidate.
type Clause struct {
	Evidence   policy.Evidence `json:"evidence"`
	Predicates []policy.Expr   `json:"predicates"`
}

type ClauseChange struct {
	ClauseID string  `json:"clause_id"`
	Kind     string  `json:"kind"`
	Old      *Clause `json:"old,omitempty"`
	New      *Clause `json:"new,omitempty"`
}

func clauses(p policy.Policy) map[string]*Clause {
	out := make(map[string]*Clause, len(p.Evidence))
	for id, e := range p.Evidence {
		out[id] = &Clause{Evidence: e}
	}
	var walk func(policy.Expr)
	walk = func(e policy.Expr) {
		if c := out[e.ClauseID]; c != nil {
			c.Predicates = append(c.Predicates, e)
		}
		for _, child := range e.Children {
			walk(child)
		}
	}
	walk(p.Expression)
	return out
}

// Preserve logic-only changes (e.g. any to all) separately from changes
// to cited predicates. Leaves carry their stable IDs in the skeleton.
func structure(e policy.Expr) policy.Expr {
	if e.ClauseID != "" {
		return policy.Expr{ClauseID: e.ClauseID}
	}
	node := policy.Expr{Op: e.Op}
	for _, child := range e.Children {
		node.Children = append(node.Children, structure(child))
	}
	return node
}

func diff(old, next policy.Policy) ([]ClauseChange, bool) {
	a, b := clauses(old), clauses(next)
	ids := maps.Clone(a)
	maps.Copy(ids, b)
	var changes []ClauseChange
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		change := ClauseChange{ClauseID: id, Old: a[id], New: b[id]}
		switch {
		case change.Old == nil:
			change.Kind = "added"
		case change.New == nil:
			change.Kind = "removed"
		case !reflect.DeepEqual(change.Old, change.New):
			change.Kind = "changed"
		default:
			continue
		}
		changes = append(changes, change)
	}
	return changes, !reflect.DeepEqual(structure(old.Expression), structure(next.Expression))
}
