package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"net/netip"
	"os"
	"os/signal"

	"github.com/jpillora/mitsubishi-aircon-go-sdk/pkg/aircon"
)

func main() {
	log.SetFlags(0)
	listen := flag.String("listen", "0.0.0.0:3610", "local IPv4 address and UDP port")
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: mitsubishi-aircon [-listen 0.0.0.0:3610] DEVICE_IP")
	}
	local, err := netip.ParseAddrPort(*listen)
	if err != nil {
		log.Fatal(err)
	}
	ip, err := netip.ParseAddr(flag.Arg(0))
	if err != nil {
		log.Fatal(err)
	}
	client, err := aircon.Listen(local)
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	device := aircon.NewDevice(ip)
	readable, _, err := client.PropertyMaps(ctx, device)
	if err != nil {
		log.Fatal(err)
	}
	state, err := client.ReadState(ctx, device, readable)
	if err != nil {
		log.Fatal(err)
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if err := out.Encode(state); err != nil {
		log.Fatal(err)
	}
}
