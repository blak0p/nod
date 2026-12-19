package osadapter

import (
	"reflect"
	"strings"
	"testing"
)

// S9: the approval is the core window only. The OS adapter has no operation
// that picks or launches a system dialog program (pinentry, zenity, kdialog,
// osascript, PowerShell dialogs), on any platform.
func TestAdapterHasNoDialogOperation(t *testing.T) {
	typ := reflect.TypeOf((*Adapter)(nil)).Elem()
	for i := 0; i < typ.NumMethod(); i++ {
		name := strings.ToLower(typ.Method(i).Name)
		for _, bad := range []string{"prompt", "dialog", "approval", "askpass"} {
			if strings.Contains(name, bad) {
				t.Errorf("Adapter has the method %s: approval dialogs were removed (S9)", typ.Method(i).Name)
			}
		}
	}
}
