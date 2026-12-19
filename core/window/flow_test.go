package window

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
	"unsafe"

	webview "github.com/abemedia/go-webview"
)

// fakeNative stands in for the webview: nothing is drawn and no library is
// loaded. Run blocks until Terminate; onRun lets a test play the human.
type fakeNative struct {
	mu        sync.Mutex
	bound     map[string]any
	html      string
	terminate chan struct{}
	once      sync.Once
	events    []string
	onRun     func(f *fakeNative)
}

func newFakeNative() *fakeNative {
	return &fakeNative{bound: map[string]any{}, terminate: make(chan struct{})}
}

func (f *fakeNative) log(e string) {
	f.mu.Lock()
	f.events = append(f.events, e)
	f.mu.Unlock()
}
func (f *fakeNative) Run() {
	f.log("run")
	if f.onRun != nil {
		go f.onRun(f)
	}
	<-f.terminate
	f.log("run-returned")
}
func (f *fakeNative) Terminate()                     { f.once.Do(func() { close(f.terminate) }) }
func (f *fakeNative) Dispatch(g func())              { go g() }
func (f *fakeNative) Destroy()                       { f.log("destroy") }
func (f *fakeNative) Window() unsafe.Pointer         { return nil }
func (f *fakeNative) SetTitle(string)                {}
func (f *fakeNative) SetSize(int, int, webview.Hint) {}
func (f *fakeNative) Navigate(string)                {}
func (f *fakeNative) SetHtml(h string)               { f.html = h }
func (f *fakeNative) Init(string)                    {}
func (f *fakeNative) Eval(string)                    {}
func (f *fakeNative) Bind(name string, fn any) error {
	f.bound[name] = fn
	return nil
}
func (f *fakeNative) Unbind(string) error { return nil }

func (f *fakeNative) approve(values []string) string {
	return f.bound["nodApprove"].(func([]string) string)(values)
}
func (f *fakeNative) deny() { f.bound["nodDeny"].(func())() }

func TestOpenApprovalThroughBinding(t *testing.T) {
	f := newFakeNative()
	f.onRun = func(f *fakeNative) {
		if msg := f.approve([]string{"s3cret-value"}); msg != "" {
			t.Error(msg)
		}
	}
	res, err := open(context.Background(), samplePage(), func() nativeWindow { return f })
	if err != nil {
		t.Fatal(err)
	}
	if !res.Approved || len(res.Values) != 1 || res.Values[0] != "s3cret-value" {
		t.Fatalf("result = %+v", res)
	}
	if f.html == "" || contains(f.html, "s3cret-value") {
		t.Fatal("the page must be set and must never contain a value")
	}
	if last := f.events[len(f.events)-1]; last != "destroy" {
		t.Fatalf("events = %v, destroy must come last", f.events)
	}
}

func TestOpenRejectedApprovalLeavesWindowOpen(t *testing.T) {
	f := newFakeNative()
	f.onRun = func(f *fakeNative) {
		if msg := f.approve([]string{""}); msg == "" {
			t.Error("empty value accepted")
		}
		select {
		case <-f.terminate:
			t.Error("the window closed after a rejected approval")
		case <-time.After(50 * time.Millisecond):
		}
		f.deny()
	}
	res, err := open(context.Background(), samplePage(), func() nativeWindow { return f })
	if err != nil || res.Approved {
		t.Fatalf("res = %+v err = %v", res, err)
	}
}

func TestOpenDenyAndClosedWindow(t *testing.T) {
	f := newFakeNative()
	f.onRun = func(f *fakeNative) { f.deny() }
	res, err := open(context.Background(), samplePage(), func() nativeWindow { return f })
	if err != nil || res.Approved || res.Values != nil {
		t.Fatalf("deny: res = %+v err = %v", res, err)
	}
	// Closing the window: the loop ends with no answer.
	g := newFakeNative()
	g.onRun = func(g *fakeNative) { g.Terminate() }
	res, err = open(context.Background(), samplePage(), func() nativeWindow { return g })
	if err != nil || res.Approved {
		t.Fatalf("closed: res = %+v err = %v", res, err)
	}
}

func TestOpenContextCancelClosesWindowBeforeDestroy(t *testing.T) {
	f := newFakeNative()
	ctx, cancel := context.WithCancel(context.Background())
	f.onRun = func(*fakeNative) { cancel() }
	_, err := open(ctx, samplePage(), func() nativeWindow { return f })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if last := f.events[len(f.events)-1]; last != "destroy" {
		t.Fatalf("events = %v", f.events)
	}
}

func TestOpenNilWindowIsUnavailable(t *testing.T) {
	_, err := open(context.Background(), samplePage(), func() nativeWindow { return nil })
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

// go-webview panics (nil interface conversion) when a bound function returns
// error and the value is nil, so no bound function may return error.
func TestBoundFunctionsReturnNoError(t *testing.T) {
	f := newFakeNative()
	f.onRun = func(f *fakeNative) { f.deny() }
	if _, err := open(context.Background(), samplePage(), func() nativeWindow { return f }); err != nil {
		t.Fatal(err)
	}
	errType := reflect.TypeOf((*error)(nil)).Elem()
	if len(f.bound) == 0 {
		t.Fatal("nothing was bound")
	}
	for name, fn := range f.bound {
		ft := reflect.TypeOf(fn)
		for i := 0; i < ft.NumOut(); i++ {
			if ft.Out(i).Implements(errType) {
				t.Errorf("%s returns %v: go-webview panics on a nil error", name, ft.Out(i))
			}
		}
	}
}

func TestApproveFailureMessageReachesPage(t *testing.T) {
	f := newFakeNative()
	var msg string
	f.onRun = func(f *fakeNative) {
		msg = f.approve([]string{""})
		f.deny()
	}
	if _, err := open(context.Background(), samplePage(), func() nativeWindow { return f }); err != nil {
		t.Fatal(err)
	}
	if msg == "" {
		t.Fatal("a rejected approval must return a non-empty message")
	}
	if contains(msg, "s3cret") {
		t.Fatalf("message leaks a value: %q", msg)
	}
}
