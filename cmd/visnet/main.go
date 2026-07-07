// Command visnet is the backend for the real-time network traffic
// visualization app. It captures live packets (or generates synthetic demo
// traffic) and streams classified events to browser clients over WebSocket.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"visual-network/internal/capture"
	"visual-network/internal/demo"
	"visual-network/internal/geo"
	"visual-network/internal/model"
	"visual-network/internal/server"
)

// runner is a traffic source that can be started with Run.
type runner interface {
	model.Source
	Run(ctx context.Context) error
}

// version is stamped at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	iface := flag.String("iface", "", "network interface to capture (default: first non-loopback up interface)")
	port := flag.Int("port", 8080, "HTTP port to serve on")
	demoMode := flag.Bool("demo", false, "run without capture using a synthetic traffic generator")
	geoipDB := flag.String("geoipdb", "", "path to a MaxMind GeoLite2-City database for host geolocation (optional; reverse DNS works regardless)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}

	var src runner
	var geoSrc geo.Source
	if *demoMode {
		d := demo.New()
		src = d
		geoSrc = d // demo supplies its own hardcoded geo/rdns metadata
		log.Printf("starting in demo mode (synthetic traffic, iface=%s)", src.Iface())
	} else {
		eng, err := capture.New(*iface)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		src = eng
		log.Printf("capturing on interface %s (local IPs: %v)", eng.Iface(), eng.LocalIPs())

		var db *geo.CityDB
		if *geoipDB != "" {
			db, err = geo.OpenCityDB(*geoipDB)
			if err != nil {
				log.Printf("warning: failed to open GeoIP database %q: %v (continuing with geo lookups disabled)", *geoipDB, err)
				db = nil
			}
		}
		geoSrc = geo.NewEnricher(db) // reverse DNS always on; geo lookups only if db != nil
	}

	// Cancel everything on SIGINT/SIGTERM for a graceful shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Start the traffic source.
	srcErr := make(chan error, 1)
	go func() { srcErr <- src.Run(ctx) }()

	srv := server.New(server.Options{
		Port:      *port,
		Iface:     src.Iface(),
		LocalIPs:  src.LocalIPs(),
		Demo:      src.Demo(),
		Events:    src.Events(),
		GeoSource: geoSrc,
	})

	if err := srv.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "server error: %v\n", err)
		os.Exit(1)
	}

	// Allow the source goroutine to unwind after shutdown.
	<-srcErr
	log.Printf("shutdown complete")
}
