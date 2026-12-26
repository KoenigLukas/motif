package bluetooth

import (
	"strings"

	"github.com/godbus/dbus/v5"
)

// objects is the controller's copy of the BlueZ and BlueALSA object trees:
// path, interface, property. It is filled from GetManagedObjects and kept
// current from the ObjectManager and Properties signals, so no decision
// needs a Get that could return an older value than a signal already
// showed (an immediate Get of Alias returned the old name, adapter step b).
type objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant

func (o objects) store(path dbus.ObjectPath, iface string, props map[string]dbus.Variant) {
	if o[path] == nil {
		o[path] = map[string]map[string]dbus.Variant{}
	}
	if o[path][iface] == nil {
		o[path][iface] = map[string]dbus.Variant{}
	}
	for k, v := range props {
		o[path][iface][k] = v
	}
}

// load merges a GetManagedObjects reply.
func (o objects) load(body []any) bool {
	if len(body) != 1 {
		return false
	}
	all, ok := body[0].(map[dbus.ObjectPath]map[string]map[string]dbus.Variant)
	if !ok {
		return false
	}
	for path, ifs := range all {
		for iface, props := range ifs {
			o.store(path, iface, props)
		}
	}
	return true
}

// apply updates the tree from a signal; it ignores signals it does not know
// and bodies of the wrong shape.
func (o objects) apply(s *dbus.Signal) {
	switch s.Name {
	case sigPropsChanged:
		if len(s.Body) < 2 {
			return
		}
		iface, _ := s.Body[0].(string)
		changed, _ := s.Body[1].(map[string]dbus.Variant)
		if iface == "" {
			return
		}
		o.store(s.Path, iface, changed)
		if len(s.Body) > 2 {
			invalid, _ := s.Body[2].([]string)
			for _, k := range invalid {
				delete(o[s.Path][iface], k)
			}
		}
	case sigIfacesAdded:
		if len(s.Body) < 2 {
			return
		}
		path, _ := s.Body[0].(dbus.ObjectPath)
		ifs, _ := s.Body[1].(map[string]map[string]dbus.Variant)
		for iface, props := range ifs {
			o.store(path, iface, props)
		}
	case sigIfacesRemove:
		if len(s.Body) < 2 {
			return
		}
		path, _ := s.Body[0].(dbus.ObjectPath)
		names, _ := s.Body[1].([]string)
		for _, iface := range names {
			delete(o[path], iface)
		}
		if len(o[path]) == 0 {
			delete(o, path)
		}
	}
}

func (o objects) has(path dbus.ObjectPath, iface string) bool {
	_, ok := o[path][iface]
	return ok
}

func (o objects) prop(path dbus.ObjectPath, iface, name string) (any, bool) {
	v, ok := o[path][iface][name]
	if !ok {
		return nil, false
	}
	return v.Value(), true
}

func (o objects) boolProp(path dbus.ObjectPath, iface, name string) bool {
	v, _ := o.prop(path, iface, name)
	b, _ := v.(bool)
	return b
}

func (o objects) strProp(path dbus.ObjectPath, iface, name string) string {
	v, _ := o.prop(path, iface, name)
	s, _ := v.(string)
	return s
}

// devicesOf lists the Device1 objects of an adapter.
func (o objects) devicesOf(adapter dbus.ObjectPath) []dbus.ObjectPath {
	var out []dbus.ObjectPath
	prefix := string(adapter) + "/"
	for path, ifs := range o {
		if _, ok := ifs[deviceIface]; ok && strings.HasPrefix(string(path), prefix) {
			out = append(out, path)
		}
	}
	return out
}

// bonded reports whether BlueZ holds a key for the device. Bonded came
// before Paired during the recorded pairing; either one is a bond.
func (o objects) bonded(dev dbus.ObjectPath) bool {
	return o.boolProp(dev, deviceIface, "Paired") || o.boolProp(dev, deviceIface, "Bonded")
}

// transportOf returns the A2DP sink transport of a device, "" when there is
// none. Its path changes across reconnects (fd0, then sep52/fd1), so it is
// found by its Device property.
func (o objects) transportOf(dev dbus.ObjectPath) dbus.ObjectPath {
	for path, ifs := range o {
		props, ok := ifs[transportIface]
		if !ok {
			continue
		}
		d, _ := props["Device"].Value().(dbus.ObjectPath)
		u, _ := props["UUID"].Value().(string)
		if d == dev && strings.EqualFold(u, a2dpSink) {
			return path
		}
	}
	return ""
}

// pcmOf returns BlueALSA's capture PCM of a device ("source" mode, A2DP),
// "" when there is none.
func (o objects) pcmOf(dev dbus.ObjectPath) dbus.ObjectPath {
	for path, ifs := range o {
		props, ok := ifs[pcmIface]
		if !ok {
			continue
		}
		d, _ := props["Device"].Value().(dbus.ObjectPath)
		t, _ := props["Transport"].Value().(string)
		if d == dev && strings.HasPrefix(t, "A2DP") && strings.HasSuffix(string(path), "/a2dpsnk/source") {
			return path
		}
	}
	return ""
}
