package window

import (
	"strings"
	"sync"
	"testing"
)

func TestDecisionApproveStoresValuesOnce(t *testing.T) {
	d := newDecision(2)
	if err := d.approve([]string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if err := d.approve([]string{"x", "y"}); err == nil {
		t.Fatal("a second decision must be refused")
	}
	d.deny()
	res := d.result()
	if !res.Approved || len(res.Values) != 2 || res.Values[0] != "a" || res.Values[1] != "b" {
		t.Fatalf("result = %+v", res)
	}
}

func TestDecisionRejectsWrongCountOrEmptyValueAndStaysUndecided(t *testing.T) {
	for _, vals := range [][]string{nil, {"a"}, {"a", ""}, {"a", "b", "c"}} {
		d := newDecision(2)
		err := d.approve(vals)
		if err == nil {
			t.Fatalf("approve(%q) accepted", vals)
		}
		if strings.Contains(err.Error(), "a") && len(vals) > 0 && vals[0] == "secretvalue" {
			t.Fatal("error leaks a value")
		}
		if res := d.result(); res.Approved {
			t.Fatalf("approve(%q) left the decision approved", vals)
		}
		// still undecided: a later valid approval works
		if err := d.approve([]string{"a", "b"}); err != nil {
			t.Fatalf("valid approval after a rejected one: %v", err)
		}
	}
}

func TestDecisionErrorNeverContainsValues(t *testing.T) {
	d := newDecision(2)
	err := d.approve([]string{"secretvalue", ""})
	if err == nil || strings.Contains(err.Error(), "secretvalue") {
		t.Fatalf("err = %v", err)
	}
}

func TestDecisionDenyWinsFirst(t *testing.T) {
	d := newDecision(1)
	d.deny()
	if err := d.approve([]string{"a"}); err == nil {
		t.Fatal("approve after deny accepted")
	}
	if d.result().Approved {
		t.Fatal("approved after deny")
	}
}

func TestDecisionConcurrent(t *testing.T) {
	d := newDecision(1)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); _ = d.approve([]string{"v"}) }()
		go func() { defer wg.Done(); d.deny() }()
	}
	wg.Wait()
	res := d.result()
	if res.Approved && len(res.Values) != 1 {
		t.Fatalf("inconsistent result %+v", res)
	}
}
