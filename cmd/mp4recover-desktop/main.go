//go:build desktop

// Command mp4recover-desktop opens the service page in a window.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"sync"

	"github.com/deepch/mp4-recovery-tools/internal/httpapi"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App is the window binding. OpenFile and SaveFile open system dialogs.
type App struct {
	ctx context.Context
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
}

// OpenFile opens the system file dialog.
func (a *App) OpenFile() (string, error) {
	if a.ctx == nil {
		return "", errors.New("window is not ready")
	}
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Browse",
	})
}

// SaveFile opens the system save dialog. suggested is the dialog's file name.
func (a *App) SaveFile(suggested string) (string, error) {
	if a.ctx == nil {
		return "", errors.New("window is not ready")
	}
	return runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		DefaultFilename: suggested,
	})
}

// listen starts the service on 127.0.0.1:0 with local paths enabled.
// The returned stop function shuts the service down and deletes its jobs.
func listen() (string, func(), error) {
	cfg := httpapi.FromEnv()
	dir, err := os.MkdirTemp("", "mp4recover-")
	if err != nil {
		return "", nil, err
	}
	cfg.Dir = dir
	cfg.AllowLocalPath = true
	cfg.Shell = "desktop"
	srv, err := httpapi.New(cfg)
	if err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		srv.Close()
		os.RemoveAll(dir)
		return "", nil, err
	}
	go func() {
		err := srv.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("listen", "err", err)
		}
	}()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), cfg.Shutdown)
			defer cancel()
			if err := srv.Shutdown(ctx); err != nil {
				slog.Error("shutdown", "err", err)
			}
			if err := os.RemoveAll(dir); err != nil {
				slog.Error("cleanup", "err", err)
			}
		})
	}
	return "http://" + ln.Addr().String(), stop, nil
}

// runWindow opens base in the window. The asset handler forwards every
// request to that address so the page and the dialog bindings share one origin.
func runWindow(base string, stop func()) error {
	target, err := url.Parse(base)
	if err != nil {
		return err
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	director := proxy.Director
	proxy.Director = func(req *http.Request) {
		director(req)
		req.Host = target.Host
	}
	app := &App{}
	return wails.Run(&options.App{
		Title:            "mp4recover",
		Width:            960,
		Height:           800,
		BackgroundColour: options.NewRGB(12, 13, 15),
		AssetServer: &assetserver.Options{
			Handler: proxy,
		},
		OnStartup: app.startup,
		OnShutdown: func(context.Context) {
			stop()
		},
		Bind: []any{app},
		DragAndDrop: &options.DragAndDrop{
			DisableWebViewDrop: true,
		},
	})
}

func main() {
	if os.Getenv("MP4RECOVER_LOG") == "json" {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	} else {
		slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil)))
	}
	base, stop, err := listen()
	if err != nil {
		slog.Error("start", "err", err)
		os.Exit(1)
	}
	err = runWindow(base, stop)
	stop()
	if err != nil {
		slog.Error("window", "err", err)
		os.Exit(1)
	}
}
