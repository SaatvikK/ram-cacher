package cache

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestExplainDenied(t *testing.T) {
	const hint = "needs root, or a polkit rule"
	cases := []struct {
		name     string
		err      error
		wantHint bool
	}{
		{"interactive auth required", dbus.Error{Name: "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired", Body: []any{"Interactive authentication required."}}, true},
		{"access denied", dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied", Body: []any{"Access denied"}}, true},
		{"pointer form", &dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"}, true},
		{"wrapped", fmt.Errorf("stopping x: %w", dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"}), true},
		{"unit not found", dbus.Error{Name: "org.freedesktop.systemd1.NoSuchUnit", Body: []any{"Unit x.service not found."}}, false},
		{"plain error", errors.New("something else"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := explainDeniedPerms(c.err)
			if strings.Contains(got.Error(), hint) != c.wantHint {
				t.Errorf("explainDeniedPerms(%v) = %q, want hint: %v", c.err, got, c.wantHint)
			}
			// the original error is still inside (compared by name: a dbus.Error holding a
			// slice can't be compared with ==, so errors.Is can't be used)
			var orig dbus.Error
			if errors.As(c.err, &orig) {
				var inside dbus.Error
				if !errors.As(got, &inside) || inside.Name != orig.Name {
					t.Error("the original D-Bus error should still be wrapped inside")
				}
			} else if !strings.Contains(got.Error(), c.err.Error()) {
				t.Error("the original error's text should still be there")
			}
		})
	}
}
