// Package aircon controls ECHONET Lite home air conditioners on the local network.
package aircon

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"
)

const (
	Port      = 3610
	get       = 0x62
	getOK     = 0x72
	getSNA    = 0x52
	set       = 0x61
	setOK     = 0x71
	setSNA    = 0x51
	frameSize = 12
)

// Object identifies an ECHONET Lite class group, class and instance.
type Object [3]byte

const airconGroup, airconClass = 0x01, 0x30

// Device identifies one air conditioner instance at an IPv4 endpoint.
type Device struct {
	Address  netip.AddrPort
	Instance byte
}

// NewDevice returns the first air conditioner instance at a LAN address.
func NewDevice(ip netip.Addr) Device {
	return Device{Address: netip.AddrPortFrom(ip, Port), Instance: 1}
}

// Client uses one UDP socket for all requests. Its methods are safe for concurrent use.
type Client struct {
	conn   *net.UDPConn
	lock   chan struct{}
	source Object
}

// Listen opens the local UDP socket. Use 0.0.0.0:3610 for Mitsubishi adapters,
// which address replies to port 3610 regardless of the request's source port.
func Listen(local netip.AddrPort) (*Client, error) {
	if !local.Addr().Is4() {
		return nil, errors.New("an IPv4 listen address is required")
	}
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(local))
	if err != nil {
		return nil, fmt.Errorf("listen for ECHONET Lite: %w", err)
	}
	return &Client{conn: conn, lock: make(chan struct{}, 1), source: Object{0x05, 0xff, 0x02}}, nil
}

func (c *Client) Close() error { return c.conn.Close() }

type property struct {
	code byte
	data []byte
}

type frame struct {
	id      [2]byte
	source  Object
	target  Object
	service byte
	props   []property
}

func (f frame) encode() []byte {
	data := []byte{0x10, 0x81, f.id[0], f.id[1], f.source[0], f.source[1], f.source[2],
		f.target[0], f.target[1], f.target[2], f.service, byte(len(f.props))}
	for _, p := range f.props {
		data = append(data, p.code, byte(len(p.data)))
		data = append(data, p.data...)
	}
	return data
}

func decode(data []byte) (frame, error) {
	if len(data) < frameSize || data[0] != 0x10 || data[1] != 0x81 {
		return frame{}, errors.New("invalid ECHONET Lite frame header")
	}
	f := frame{
		id: [2]byte(data[2:4]), source: Object(data[4:7]), target: Object(data[7:10]),
		service: data[10], props: make([]property, 0, int(data[11])),
	}
	count := int(data[11])
	data = data[frameSize:]
	var seen [256]bool
	for range count {
		if len(data) < 2 || len(data)-2 < int(data[1]) || seen[data[0]] {
			return frame{}, errors.New("invalid ECHONET Lite property list")
		}
		end := 2 + int(data[1])
		f.props = append(f.props, property{data[0], data[2:end]})
		seen[data[0]] = true
		data = data[end:]
	}
	if len(data) != 0 {
		return frame{}, errors.New("unexpected ECHONET Lite frame data")
	}
	return f, nil
}

func (c *Client) exchange(ctx context.Context, device Device, service byte, properties []property) (frame, error) {
	if !device.Address.Addr().Is4() || device.Address.Port() == 0 || device.Instance == 0 {
		return frame{}, errors.New("a valid IPv4 device endpoint and instance are required")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	select {
	case c.lock <- struct{}{}:
		defer func() { <-c.lock }()
	case <-ctx.Done():
		return frame{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return frame{}, err
	}
	deadline, _ := ctx.Deadline()
	if err := c.conn.SetDeadline(deadline); err != nil {
		return frame{}, err
	}
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = c.conn.SetDeadline(time.Now())
		close(interrupted)
	})
	defer func() {
		if !stop() {
			<-interrupted
		}
	}()

	request := frame{source: c.source, target: Object{airconGroup, airconClass, device.Instance}, service: service, props: properties}
	rand.Read(request.id[:])
	if _, err := c.conn.WriteToUDPAddrPort(request.encode(), device.Address); err != nil {
		return frame{}, err
	}
	buffer := make([]byte, 2048)
	for {
		n, sender, err := c.conn.ReadFromUDPAddrPort(buffer)
		if err != nil {
			if ctx.Err() != nil {
				return frame{}, ctx.Err()
			}
			return frame{}, fmt.Errorf("receive ECHONET Lite response from %s: %w", device.Address, err)
		}
		if sender != device.Address {
			continue
		}
		response, err := decode(buffer[:n])
		if err != nil || response.id != request.id || response.source != request.target || response.target != request.source {
			continue
		}
		switch {
		case service == get && (response.service == getOK || response.service == getSNA):
			return response, nil
		case service == set && response.service == setOK:
			if len(response.props) != len(properties) {
				return frame{}, errors.New("incomplete ECHONET Lite write acknowledgement")
			}
			for i, requested := range properties {
				if response.props[i].code != requested.code || len(response.props[i].data) != 0 {
					return frame{}, errors.New("invalid ECHONET Lite write acknowledgement")
				}
			}
			return response, nil
		case service == set && response.service == setSNA:
			return frame{}, errors.New("air conditioner rejected all or part of the requested change")
		}
	}
}

func (c *Client) read(ctx context.Context, device Device, codes ...byte) (map[byte][]byte, error) {
	request := make([]property, 0, len(codes))
	for _, code := range codes {
		request = append(request, property{code: code})
	}
	f, err := c.exchange(ctx, device, get, request)
	if err != nil {
		return nil, err
	}
	values := make(map[byte][]byte, len(f.props))
	for _, p := range f.props {
		if len(p.data) > 0 {
			values[p.code] = p.data
		}
	}
	return values, nil
}

// DecodePropertyMap decodes either ECHONET Lite property map representation.
func DecodePropertyMap(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("missing ECHONET Lite property map")
	}
	count := int(data[0])
	if count < 16 {
		if len(data) != count+1 {
			return nil, errors.New("invalid ECHONET Lite property list length")
		}
		return append([]byte(nil), data[1:]...), nil
	}
	if len(data) != 17 {
		return nil, errors.New("invalid ECHONET Lite property bitmap length")
	}
	codes := make([]byte, 0, count)
	for high := 8; high <= 15; high++ {
		for low := 0; low < 16; low++ {
			if data[low+1]&(1<<(high-8)) != 0 {
				codes = append(codes, byte(high<<4|low))
			}
		}
	}
	if len(codes) != count {
		return nil, errors.New("invalid ECHONET Lite property bitmap count")
	}
	return codes, nil
}

// PropertyMaps returns the supported readable and writable EPCs.
func (c *Client) PropertyMaps(ctx context.Context, device Device) (readable, writable []byte, err error) {
	values, err := c.read(ctx, device, 0x9f, 0x9e)
	if err != nil {
		return nil, nil, err
	}
	readable, err = DecodePropertyMap(values[0x9f])
	if err != nil {
		return nil, nil, err
	}
	writable, err = DecodePropertyMap(values[0x9e])
	return readable, writable, err
}

func energy(data []byte) *uint32 {
	if len(data) != 4 {
		return nil
	}
	value := binary.BigEndian.Uint32(data)
	if value >= 0xfffffffe {
		return nil
	}
	return &value
}
