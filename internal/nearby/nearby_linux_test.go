package nearby

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestChooseAdapter(t *testing.T) {
	adapterWith := func(powered bool, monitors ...string) interfaces {
		return interfaces{
			adapterAPI:     {"Powered": dbus.MakeVariant(powered)},
			monitorManager: {"SupportedMonitorTypes": dbus.MakeVariant(monitors)},
		}
	}
	for _, tc := range []struct {
		name     string
		adapters map[dbus.ObjectPath]interfaces
		want     dbus.ObjectPath
	}{
		{"off", map[dbus.ObjectPath]interfaces{"/a": adapterWith(false, "or_patterns")}, ""},
		{"cannot scan passively", map[dbus.ObjectPath]interfaces{"/a": adapterWith(true)}, ""},
		{"skips an adapter that cannot scan passively", map[dbus.ObjectPath]interfaces{"/a": adapterWith(true), "/b": adapterWith(true, "or_patterns")}, "/b"},
	} {
		got, err := chooseAdapter(tc.adapters)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("%s: got %+v, %v", tc.name, got, err)
		}
	}
}
