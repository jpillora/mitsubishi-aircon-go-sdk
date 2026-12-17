package aircon

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

const (
	Power        byte = 0x80
	Mode         byte = 0xb0
	Setpoint     byte = 0xb3
	RoomTemp     byte = 0xbb
	OutdoorTemp  byte = 0xbe
	Energy       byte = 0x85
	Fan          byte = 0xa0
	AirDirection byte = 0xa1
	Swing        byte = 0xa3
	Vertical     byte = 0xa4
	Horizontal   byte = 0xa5

	MinSetpoint = 15
	MaxSetpoint = 35
)

type setting struct {
	code byte
	name string
}

var settings = map[byte][]setting{
	Mode: {{0x41, "heat_cool"}, {0x42, "cool"}, {0x43, "heat"}, {0x44, "dry"}, {0x45, "fan_only"}},
	Fan: {{0x41, "auto"}, {0x31, "minimum"}, {0x32, "low"}, {0x33, "medium-low"}, {0x34, "medium"},
		{0x35, "medium-high"}, {0x36, "high"}, {0x37, "very-high"}, {0x38, "max"}},
	AirDirection: {{0x41, "auto"}, {0x42, "non-auto"}, {0x43, "auto-vert"}, {0x44, "auto-horiz"}},
	Swing:        {{0x31, "not-used"}, {0x41, "vert"}, {0x42, "horiz"}, {0x43, "vert-horiz"}},
	Vertical:     {{0x41, "upper"}, {0x44, "upper-central"}, {0x43, "central"}, {0x45, "lower-central"}, {0x42, "lower"}},
	Horizontal: {{0x41, "rc-right"}, {0x42, "left-lc"}, {0x43, "lc-center-rc"}, {0x44, "left-lc-rc-right"},
		{0x51, "right"}, {0x52, "rc"}, {0x54, "center"}, {0x55, "center-right"}, {0x56, "center-rc"},
		{0x57, "center-rc-right"}, {0x58, "lc"}, {0x59, "lc-right"}, {0x5a, "lc-rc"}, {0x5b, "lc-rc-right"},
		{0x5c, "lc-center"}, {0x5d, "lc-center-right"}, {0x5f, "lc-center-rc-right"}, {0x60, "left"},
		{0x61, "left-right"}, {0x62, "left-rc"}, {0x63, "left-rc-right"}, {0x64, "left-center"},
		{0x65, "left-center-right"}, {0x66, "left-center-rc"}, {0x67, "left-center-rc-right"},
		{0x69, "left-lc-right"}, {0x6a, "left-lc-rc"}, {0x6c, "left-lc-center"},
		{0x6d, "left-lc-center-right"}, {0x6e, "left-lc-center-rc"}, {0x6f, "left-lc-center-rc-right"}},
}

// Choices returns the supported names for an enumerated setting.
func Choices(epc byte) []string {
	var result []string
	if epc == Mode {
		result = append(result, "off")
	}
	for _, option := range settings[epc] {
		result = append(result, option.name)
	}
	return result
}

// State reports the current device settings and measurements. A nil measurement
// or empty setting means the value is unavailable or unsupported.
type State struct {
	On       bool            `json:"on"`
	Mode     string          `json:"mode"`
	Setpoint *int            `json:"setpoint"`
	RoomTemp *int            `json:"room_temperature"`
	Outdoor  *int            `json:"outdoor_temperature"`
	EnergyWh *uint32         `json:"energy_wh"`
	Settings map[byte]string `json:"settings"`
}

// FanPercentage reports the selected fan strength. Zero means Auto. The
// second result is false when the device did not report a valid fan setting.
func (s State) FanPercentage() (int, bool) {
	options := settings[Fan]
	for level, option := range options {
		if option.name == s.Settings[Fan] {
			steps := len(options) - 1
			return (level*100 + steps/2) / steps, true
		}
	}
	return 0, false
}

var stateCodes = []byte{Power, Mode, Setpoint, RoomTemp, OutdoorTemp, Energy, Fan, AirDirection, Swing, Vertical, Horizontal}

// ReadState polls the device. Pass its readable property map to skip unsupported
// properties, or nil to try all supported properties.
func (c *Client) ReadState(ctx context.Context, device Device, readable []byte) (State, error) {
	codes := slices.DeleteFunc(slices.Clone(stateCodes), func(code byte) bool {
		return readable != nil && !slices.Contains(readable, code)
	})
	values := make(map[byte][]byte)
	// MAC-568IF-E adapters return at most ten properties in one response.
	for batch := range slices.Chunk(codes, 10) {
		reply, err := c.read(ctx, device, batch...)
		if err != nil {
			return State{}, err
		}
		for code, value := range reply {
			values[code] = value
		}
	}
	power := values[Power]
	if len(power) != 1 || (power[0] != 0x30 && power[0] != 0x31) {
		return State{}, errors.New("missing or invalid air conditioner power status")
	}
	s := State{
		On: power[0] == 0x30, Settings: make(map[byte]string), EnergyWh: energy(values[Energy]),
		RoomTemp: temperature(values[RoomTemp], true), Outdoor: temperature(values[OutdoorTemp], true),
		Setpoint: temperature(values[Setpoint], false),
	}
	s.Mode = nameOf(Mode, values[Mode])
	if !s.On {
		s.Mode = "off"
	}
	for _, code := range []byte{Fan, AirDirection, Swing, Vertical, Horizontal} {
		if name := nameOf(code, values[code]); name != "" {
			s.Settings[code] = name
		}
	}
	return s, nil
}

func temperature(data []byte, measured bool) *int {
	if len(data) != 1 {
		return nil
	}
	value := int(data[0])
	if measured {
		value = int(int8(data[0]))
		if value < -127 || value > 125 {
			return nil
		}
	} else if value > 50 {
		return nil
	}
	return &value
}

func nameOf(epc byte, data []byte) string {
	if len(data) != 1 {
		return ""
	}
	for _, option := range settings[epc] {
		if option.code == data[0] {
			return option.name
		}
	}
	return ""
}

// SetMode changes power and, when turning on, the requested operating mode.
func (c *Client) SetMode(ctx context.Context, device Device, mode string) error {
	if mode == "off" {
		_, err := c.exchange(ctx, device, set, []property{{Power, []byte{0x31}}})
		return err
	}
	code, err := codeOf(Mode, mode)
	if err != nil {
		return err
	}
	_, err = c.exchange(ctx, device, set, []property{{Power, []byte{0x30}}, {Mode, []byte{code}}})
	return err
}

// SetTemperature sets the target in whole degrees Celsius.
func (c *Client) SetTemperature(ctx context.Context, device Device, degrees int) error {
	if degrees < MinSetpoint || degrees > MaxSetpoint {
		return fmt.Errorf("temperature must be between %d and %d °C", MinSetpoint, MaxSetpoint)
	}
	_, err := c.exchange(ctx, device, set, []property{{Setpoint, []byte{byte(degrees)}}})
	return err
}

// SetFanPercentage selects Auto at zero and the nearest manual fan speed
// between 1 and 100 percent. It leaves the air conditioner's power mode alone.
func (c *Client) SetFanPercentage(ctx context.Context, device Device, percent int) error {
	if percent < 0 || percent > 100 {
		return errors.New("fan percentage must be between 0 and 100")
	}
	options := settings[Fan]
	level := 0
	if percent > 0 {
		level = max(1, (percent*(len(options)-1)+50)/100)
	}
	return c.SetSetting(ctx, device, Fan, options[level].name)
}

// SetSetting changes a fan or airflow setting.
func (c *Client) SetSetting(ctx context.Context, device Device, epc byte, value string) error {
	if epc == Mode {
		return c.SetMode(ctx, device, value)
	}
	code, err := codeOf(epc, value)
	if err != nil {
		return err
	}
	_, err = c.exchange(ctx, device, set, []property{{epc, []byte{code}}})
	return err
}

func codeOf(epc byte, name string) (byte, error) {
	for _, option := range settings[epc] {
		if option.name == name {
			return option.code, nil
		}
	}
	return 0, fmt.Errorf("invalid setting %q for EPC %02x", name, epc)
}
