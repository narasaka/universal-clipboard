package iphone

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielpaulus/go-ios/ios/xpc"
	"github.com/google/uuid"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
)

const (
	boardService        = "com.apple.coredevice.pasteboardservice"
	notificationService = "com.apple.mobile.notification_proxy.shim.remote"
	timeout             = 8 * time.Second
)

type tunnel struct {
	stack  *stack.Stack
	remote tcpip.Address
	rsd    uint16
}

// CoreDeviceProxy carries IPv6 packets over the paired connection. Keep the
// network entirely in process so a user service needs no TUN device or root.
func openTunnel(ctx context.Context, conn net.Conn) (*tunnel, error) {
	const request = `{"type":"clientHandshakeRequest","mtu":1280}`
	conn.SetDeadline(time.Now().Add(timeout))
	if _, err := io.WriteString(conn, "CDTunnel\x00"+string(byte(len(request)))+request); err != nil {
		return nil, err
	}
	var hdr [10]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return nil, err
	}
	if string(hdr[:8]) != "CDTunnel" {
		return nil, errors.New("invalid CoreDevice handshake")
	}
	var reply struct {
		ServerAddress    string
		ServerRSDPort    uint16
		ClientParameters struct {
			Address string
			MTU     uint32
		}
	}
	data := make([]byte, binary.BigEndian.Uint16(hdr[8:]))
	if _, err := io.ReadFull(conn, data); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return nil, err
	}
	client := reply.ClientParameters
	local, _ := netip.ParseAddr(client.Address)
	remote, _ := netip.ParseAddr(reply.ServerAddress)
	if !local.Is6() || !remote.Is6() || reply.ServerRSDPort == 0 || client.MTU < 1280 || client.MTU > 65535 {
		return nil, errors.New("invalid CoreDevice tunnel parameters")
	}
	conn.SetDeadline(time.Time{})
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv6.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol},
	})
	link := channel.New(8192, client.MTU, "")
	if err := s.CreateNIC(1, link); err != nil {
		s.Close()
		return nil, errors.New(err.String())
	}
	addr := tcpip.ProtocolAddress{Protocol: ipv6.ProtocolNumber, AddressWithPrefix: tcpip.AddressWithPrefix{Address: tcpip.AddrFrom16(local.As16()), PrefixLen: 64}}
	if err := s.AddProtocolAddress(1, addr, stack.AddressProperties{}); err != nil {
		s.Close()
		return nil, errors.New(err.String())
	}
	s.SetRouteTable([]tcpip.Route{{Destination: header.IPv6EmptySubnet, NIC: 1}})
	ctx, cancel := context.WithCancel(ctx)
	context.AfterFunc(ctx, func() { conn.Close(); s.Close() })
	go func() {
		defer cancel()
		for {
			packet, err := readPacket(conn, client.MTU)
			if err != nil {
				return
			}
			pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(packet)})
			link.InjectInbound(ipv6.ProtocolNumber, pkt)
			pkt.DecRef()
		}
	}()
	go func() {
		defer cancel()
		for {
			pkt := link.ReadContext(ctx)
			if pkt == nil {
				return
			}
			v := pkt.ToView()
			pkt.DecRef()
			_, err := conn.Write(v.AsSlice())
			v.Release()
			if err != nil {
				return
			}
		}
	}()
	return &tunnel{s, tcpip.AddrFrom16(remote.As16()), reply.ServerRSDPort}, nil
}

func readPacket(r io.Reader, mtu uint32) ([]byte, error) {
	p := make([]byte, mtu)
	if _, err := io.ReadFull(r, p[:40]); err != nil {
		return nil, err
	}
	n := 40 + int(binary.BigEndian.Uint16(p[4:6]))
	if p[0]>>4 != 6 || n > len(p) {
		return nil, errors.New("invalid IPv6 packet")
	}
	_, err := io.ReadFull(r, p[40:n])
	return p[:n], err
}

func (t *tunnel) dial(ctx context.Context, port uint16) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c, err := gonet.DialContextTCP(ctx, t.stack, tcpip.FullAddress{NIC: 1, Addr: t.remote, Port: port}, ipv6.ProtocolNumber)
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Now().Add(timeout))
	return c, nil
}

type deviceServices struct {
	ecid                                 uint64
	board, notifications, image, cryptex uint16
}

func (t *tunnel) services(ctx context.Context, id string) (deviceServices, error) {
	c, err := t.dial(ctx, t.rsd)
	if err != nil {
		return deviceServices{}, err
	}
	defer c.Close()
	x, err := connectXPC(c, 1)
	if err != nil {
		return deviceServices{}, err
	}
	handshake := dict{
		"MessageType":              "Handshake",
		"MessagingProtocolVersion": uint64(7),
		"UUID":                     uuid.New(),
		"Properties": dict{
			"RemoteXPCVersionFlags":      uint64(0x0100000000000006),
			"SensitivePropertiesVisible": true,
		},
		"Services": dict{},
	}
	if err := x.send(1, xpc.Message{Flags: xpc.AlwaysSetFlag | xpc.DataFlag, Id: 1, Body: handshake}); err != nil {
		return deviceServices{}, err
	}
	reply, err := x.receive()
	if err != nil {
		return deviceServices{}, err
	}
	return servicePorts(reply, id)
}

func servicePorts(reply dict, id string) (deviceServices, error) {
	props, _ := reply["Properties"].(dict)
	if reply["MessageType"] != "Handshake" || props["UniqueDeviceID"] != id {
		return deviceServices{}, errors.New("unexpected iPhone")
	}
	services, _ := reply["Services"].(dict)
	port := func(name string) uint16 {
		svc, _ := services[name].(dict)
		raw, _ := svc["Port"].(string)
		n, err := strconv.ParseUint(raw, 10, 16)
		if err != nil {
			return 0
		}
		return uint16(n)
	}
	ports := deviceServices{board: port(boardService), notifications: port(notificationService), image: port("com.apple.mobile.mobile_image_mounter.shim.remote")}
	ports.ecid = chipNumber(props["UniqueChipID"])
	const cryptexService = "com.apple.security.cryptexd.remote"
	version, _ := props["OSVersion"].(string)
	major, _, _ := strings.Cut(version, ".")
	osMajor, _ := strconv.Atoi(major)
	svc, _ := services[cryptexService].(dict)
	properties, _ := svc["Properties"].(dict)
	features, _ := properties["Features"].([]any)
	if osMajor >= 27 && (len(features) == 0 || slices.Contains(features, any("CryptexInstall"))) {
		ports.cryptex = port(cryptexService)
	}
	return ports, nil
}
