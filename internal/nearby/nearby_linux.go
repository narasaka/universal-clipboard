package nearby

import (
	"context"
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/godbus/dbus/v5"
)

const (
	bluez          = "org.bluez"
	adapterAPI     = "org.bluez.Adapter1"
	deviceAPI      = "org.bluez.Device1"
	monitorAPI     = "org.bluez.AdvertisementMonitor1"
	monitorManager = "org.bluez.AdvertisementMonitorManager1"
	objectManager  = "org.freedesktop.DBus.ObjectManager"
	propertiesAPI  = "org.freedesktop.DBus.Properties"
	monitorRoot    = dbus.ObjectPath("/dev/uclip")
	monitorPath    = dbus.ObjectPath("/dev/uclip/monitor")

	manufacturerDataType = 0xff
)

type properties = map[string]dbus.Variant
type interfaces = map[string]properties

func findAdapter(ctx context.Context, conn *dbus.Conn) (dbus.ObjectPath, error) {
	var objects map[dbus.ObjectPath]interfaces
	if err := conn.Object(bluez, "/").CallWithContext(ctx, objectManager+".GetManagedObjects", dbus.FlagNoAutoStart).Store(&objects); err != nil {
		return "", ErrUnavailable
	}
	return chooseAdapter(objects)
}

func chooseAdapter(objects map[dbus.ObjectPath]interfaces) (dbus.ObjectPath, error) {
	var passive []dbus.ObjectPath
	for path, apis := range objects {
		if powered, _ := apis[adapterAPI]["Powered"].Value().(bool); !powered {
			continue
		}
		types, _ := apis[monitorManager]["SupportedMonitorTypes"].Value().([]string)
		if slices.Contains(types, "or_patterns") {
			passive = append(passive, path)
		}
	}
	if len(passive) == 0 {
		return "", ErrUnavailable
	}
	return slices.Min(passive), nil
}

func available(ctx context.Context) bool {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return false
	}
	defer conn.Close()
	_, err = findAdapter(ctx, conn)
	return err == nil
}

func Listen(ctx context.Context, company uint16) (<-chan Advert, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, ErrUnavailable
	}
	l := &listener{conn: conn, company: company, found: make(chan Advert, 64)}
	if err := l.start(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	adverts := make(chan Advert)
	go l.run(ctx, adverts)
	return adverts, nil
}

type listener struct {
	conn    *dbus.Conn
	adapter dbus.ObjectPath
	company uint16
	signals chan *dbus.Signal
	found   chan Advert
}

func (l *listener) start(ctx context.Context) error {
	var err error
	if l.adapter, err = findAdapter(ctx, l.conn); err != nil {
		return err
	}
	l.signals = make(chan *dbus.Signal, 256)
	l.conn.Signal(l.signals)
	for _, match := range [][]dbus.MatchOption{
		{dbus.WithMatchSender(bluez), dbus.WithMatchInterface(propertiesAPI), dbus.WithMatchMember("PropertiesChanged")},
		{dbus.WithMatchSender(bluez), dbus.WithMatchInterface(objectManager), dbus.WithMatchMember("InterfacesAdded")},
		{dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, bluez)},
	} {
		if err := l.conn.AddMatchSignalContext(ctx, match...); err != nil {
			return fmt.Errorf("watch Bluetooth: %w", err)
		}
	}
	return l.registerMonitor(ctx)
}

func (l *listener) registerMonitor(ctx context.Context) error {
	m := monitor{l}
	for path, api := range map[dbus.ObjectPath]string{monitorRoot: objectManager, monitorPath: monitorAPI} {
		if err := l.conn.Export(m, path, api); err != nil {
			return err
		}
	}
	if err := l.conn.Export(monitorProperties{l.company}, monitorPath, propertiesAPI); err != nil {
		return err
	}
	if err := l.conn.Object(bluez, l.adapter).CallWithContext(ctx, monitorManager+".RegisterMonitor", 0, monitorRoot).Err; err != nil {
		return fmt.Errorf("register Bluetooth monitor: %w", err)
	}
	return nil
}

func (l *listener) run(ctx context.Context, adverts chan<- Advert) {
	defer close(adverts)
	defer l.conn.Close()
	for {
		var advert Advert
		select {
		case <-ctx.Done():
			return
		case advert = <-l.found:
		case signal, ok := <-l.signals:
			if !ok || l.stopped(signal) {
				return
			}
			if advert, ok = l.parse(signal); !ok {
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case adverts <- advert:
		}
	}
}

func (l *listener) stopped(signal *dbus.Signal) bool {
	if signal.Name == "org.freedesktop.DBus.NameOwnerChanged" {
		return true
	}
	if signal.Name != propertiesAPI+".PropertiesChanged" || signal.Path != l.adapter || len(signal.Body) < 2 {
		return false
	}
	changed, _ := signal.Body[1].(properties)
	powered, ok := changed["Powered"].Value().(bool)
	return ok && !powered
}

func (l *listener) parse(signal *dbus.Signal) (Advert, bool) {
	if len(signal.Body) < 2 {
		return Advert{}, false
	}
	switch signal.Name {
	case propertiesAPI + ".PropertiesChanged":
		if api, _ := signal.Body[0].(string); api != deviceAPI {
			return Advert{}, false
		}
		changed, _ := signal.Body[1].(properties)
		return l.advert(signal.Path, changed)
	case objectManager + ".InterfacesAdded":
		path, _ := signal.Body[0].(dbus.ObjectPath)
		added, _ := signal.Body[1].(interfaces)
		return l.advert(path, added[deviceAPI])
	}
	return Advert{}, false
}

func (l *listener) advert(path dbus.ObjectPath, device properties) (Advert, bool) {
	companies, _ := device["ManufacturerData"].Value().(map[uint16]dbus.Variant)
	data, ok := companies[l.company].Value().([]byte)
	return Advert{Address: string(path), Data: data}, ok
}

type monitor struct{ *listener }

func (m monitor) GetManagedObjects() (map[dbus.ObjectPath]interfaces, *dbus.Error) {
	return map[dbus.ObjectPath]interfaces{monitorPath: {monitorAPI: monitorProperties{m.company}.all()}}, nil
}

func (m monitor) Activate() *dbus.Error { return nil }

func (m monitor) Release() *dbus.Error { return nil }

func (m monitor) DeviceLost(dbus.ObjectPath) *dbus.Error { return nil }

func (m monitor) DeviceFound(path dbus.ObjectPath) *dbus.Error {
	var device properties
	if m.conn.Object(bluez, path).Call(propertiesAPI+".GetAll", 0, deviceAPI).Store(&device) != nil {
		return nil
	}
	if advert, ok := m.advert(path, device); ok {
		select {
		case m.found <- advert:
		default:
		}
	}
	return nil
}

type monitorProperties struct{ company uint16 }

type pattern struct {
	Start   byte
	Type    byte
	Content []byte
}

func (p monitorProperties) all() properties {
	content := binary.LittleEndian.AppendUint16(nil, p.company)
	return properties{
		"Type":               dbus.MakeVariant("or_patterns"),
		"RSSISamplingPeriod": dbus.MakeVariant(uint16(0)),
		"Patterns":           dbus.MakeVariant([]pattern{{Type: manufacturerDataType, Content: content}}),
	}
}

func (p monitorProperties) GetAll(string) (properties, *dbus.Error) { return p.all(), nil }
