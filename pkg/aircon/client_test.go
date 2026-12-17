package aircon

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"
)

func TestMAC568IFEPollAndCommands(t *testing.T) {
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := Listen(netip.MustParseAddrPort("127.0.0.1:0"))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	device := Device{Address: server.LocalAddr().(*net.UDPAddr).AddrPort(), Instance: 1}
	status := map[byte][]byte{
		0x9f:  {11, Power, Mode, Setpoint, RoomTemp, OutdoorTemp, Energy, Fan, AirDirection, Swing, Vertical, Horizontal},
		0x9e:  {8, Power, Mode, Setpoint, Fan, AirDirection, Swing, Vertical, Horizontal},
		Power: {0x30}, Mode: {0x42}, Setpoint: {18}, RoomTemp: {26}, OutdoorTemp: {0xfe}, Energy: {0, 0x35, 0x95, 0xf8},
		Fan: {0x36}, AirDirection: {0x42}, Swing: {0x31}, Vertical: {0x43}, Horizontal: {0x54},
	}
	done := make(chan error, 1)
	go func() {
		defer close(done)
		buf := make([]byte, 2048)
		for requestNumber := range 20 {
			n, addr, err := server.ReadFromUDPAddrPort(buf)
			if err != nil {
				done <- err
				return
			}
			request, err := decode(buf[:n])
			if err != nil {
				done <- err
				return
			}
			reply := frame{id: request.id, source: request.target, target: request.source, service: getOK}
			for _, p := range request.props {
				if request.service == set {
					reply.service = setOK
					status[p.code] = slices.Clone(p.data)
					reply.props = append(reply.props, property{code: p.code})
				} else {
					reply.props = append(reply.props, property{code: p.code, data: status[p.code]})
				}
			}
			if requestNumber == 0 {
				unrelated := reply
				unrelated.target[2]++
				_, _ = server.WriteToUDPAddrPort(unrelated.encode(), addr)
			}
			if _, err := server.WriteToUDPAddrPort(reply.encode(), addr); err != nil {
				done <- err
				return
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	readable, writable, err := client.PropertyMaps(ctx, device)
	if err != nil || len(readable) != 11 || len(writable) != 8 {
		t.Fatalf("property maps = %x, %x, %v", readable, writable, err)
	}
	state, err := client.ReadState(ctx, device, readable)
	if err != nil || state.Mode != "cool" || state.Outdoor == nil || *state.Outdoor != -2 ||
		state.EnergyWh == nil || *state.EnergyWh != 3511800 || state.Settings[Horizontal] != "center" {
		t.Fatalf("unexpected initial state: %+v, %v", state, err)
	}
	if err := client.SetMode(ctx, device, "heat"); err != nil {
		t.Fatal(err)
	}
	if err := client.SetTemperature(ctx, device, 22); err != nil {
		t.Fatal(err)
	}
	if err := client.SetSetting(ctx, device, Fan, "auto"); err != nil {
		t.Fatal(err)
	}
	state, err = client.ReadState(ctx, device, readable)
	if err != nil || state.Mode != "heat" || state.Setpoint == nil || *state.Setpoint != 22 || state.Settings[Fan] != "auto" {
		t.Fatalf("unexpected state after commands: %+v, %v", state, err)
	}
	for _, invalid := range []int{-1, 101} {
		if err := client.SetFanPercentage(ctx, device, invalid); err == nil {
			t.Fatalf("accepted invalid fan percentage %d", invalid)
		}
	}
	for _, test := range []struct{ input, strength int }{{1, 13}, {72, 75}, {100, 100}, {0, 0}} {
		if err := client.SetFanPercentage(ctx, device, test.input); err != nil {
			t.Fatal(err)
		}
		state, err := client.ReadState(ctx, device, readable)
		if err != nil {
			t.Fatal(err)
		}
		if got, valid := state.FanPercentage(); !valid || got != test.strength || state.Mode != "heat" {
			t.Fatalf("fan input %d produced %d (valid %t) in mode %s", test.input, got, valid, state.Mode)
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPropertyBitmap(t *testing.T) {
	bitmap := []byte{16, 3, 3, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 0, 0}
	got, err := DecodePropertyMap(bitmap)
	want := []byte{0x80, 0x81, 0x82, 0x83, 0x84, 0x85, 0x86, 0x87, 0x88, 0x89, 0x8a, 0x8b, 0x8c, 0x8d, 0x90, 0x91}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("DecodePropertyMap = %x, %v", got, err)
	}
	if _, err := DecodePropertyMap(bitmap[:16]); err == nil {
		t.Fatal("accepted truncated bitmap")
	}
}
