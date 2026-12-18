package window

import (
	"errors"
	"sync"
)

// Result is what the window returned: Approved is false for Deny, Esc and a
// closed window. Values are the masked field values in Page.Fields order,
// present only when Approved.
type Result struct {
	Approved bool
	Values   []string
}

// decision is the first answer from the page; later answers are refused.
// The error texts never contain a value.
type decision struct {
	mu   sync.Mutex
	want int
	done bool
	res  Result
}

func newDecision(fields int) *decision { return &decision{want: fields} }

// approve records the approval when the page sent exactly one non-empty
// value per field. A rejected approval leaves the decision open.
func (d *decision) approve(values []string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.done {
		return errors.New("the window already answered")
	}
	if len(values) != d.want {
		return errors.New("wrong number of values")
	}
	for _, v := range values {
		if v == "" {
			return errors.New("a value is empty")
		}
	}
	d.done = true
	d.res = Result{Approved: true, Values: append([]string(nil), values...)}
	return nil
}

// deny records a denial unless the window already answered.
func (d *decision) deny() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.done = true
}

func (d *decision) result() Result {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.res
}
