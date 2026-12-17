# Mitsubishi air conditioner Go SDK

Read and control Mitsubishi Electric air conditioners over local ECHONET Lite. The SDK targets the Home Air Conditioner class (`0x0130`) on IPv4 and has no external Go dependencies. The first supported Wi-Fi adapter is the MAC-568IF-E.

```sh
go install github.com/jpillora/mitsubishi-aircon-go-sdk/cmd/mitsubishi-aircon@latest
mitsubishi-aircon 192.168.1.50
```

The CLI prints power and HVAC mode, setpoint, room and outdoor temperatures, the cumulative energy counter in watt-hours, and the fan and vane settings. The adapter responds to UDP port 3610, so run the SDK on the device LAN with that port available. In a container, use host networking or another network that gives the process its own LAN address.

The `pkg/aircon` package exposes `Listen`, `PropertyMaps`, `ReadState`, `SetMode`, `SetTemperature`, `SetFanPercentage`, and `SetSetting`. Pass the readable property map to `ReadState` to skip unsupported properties. Use `Choices` and the writable property map to construct controls. Set commands wait for the adapter's ECHONET Lite acknowledgement. A fresh `ReadState` gives the resulting values.

`SetFanPercentage(ctx, device, 50)` selects the nearest of eight manual speeds. `SetFanPercentage(ctx, device, 0)` selects Auto. `state.FanPercentage()` returns the selected percentage and a boolean indicating whether the device reported a recognized fan setting.

See the [Home Assistant add-on](https://github.com/jpillora/mitsubishi-aircon-homeassistant-addon) for MQTT climate controls and sensors. Protocol references are the [ECHONET Lite specifications](https://echonet.jp/spec-en/) and the installed [ECHONET Lite Home Assistant integration](https://github.com/scottyphillips/echonetlite_homeassistant), which uses [pychonet](https://github.com/scottyphillips/pychonet).
