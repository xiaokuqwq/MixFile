package main

import (
	"context"
	"embed"
	"flag"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/egoist/mygo"
	"github.com/xiaokuqwq/MixFile/internal/app"
)

//go:embed frontend/*
var embeddedFrontend embed.FS

func main() {
	headless := flag.Bool("headless", false, "run HTTP/WebDAV/WebUI server without desktop window")
	listen := flag.String("listen", "", "HTTP listen address (default 127.0.0.1:<port>)")
	dataDir := flag.String("data", "", "custom data directory")
	flag.Parse()

	frontendFS, err := fs.Sub(embeddedFrontend, "frontend")
	if err != nil {
		log.Fatal(err)
	}

	svc, err := app.NewService(*dataDir)
	if err != nil {
		log.Fatal(err)
	}

	addr, err := svc.StartHTTP(frontendFS, *listen)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("MixFile backend listening on http://%s (WebDAV: http://%s/webdav/)", addr, addr)

	if *headless {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = svc.StopHTTP(ctx)
		return
	}

	// Launch pure-Go MyGo desktop window (WebView2 on Windows, WebKitGTK on Linux, WKWebView on macOS).
	mygo.SetFrontend(frontendFS)
	mygo.Bind(svc)
	mygo.App.SetName("MixFile")
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:           "MixFile — 清新加密云盘",
			Width:           1180,
			Height:          760,
			MinWidth:        880,
			MinHeight:       600,
			BackgroundColor: "#FAF9F5",
			URL:             "http://" + addr + "/",
		})
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
