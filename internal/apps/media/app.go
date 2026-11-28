// Package media implements the kvmd media proxy: it fans frames out of
// ustreamer memsinks over a Unix-socket HTTP/WS server.
package media

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/htserver"
	"github.com/pikvm/pikvmgo/internal/ustreamer"
	"github.com/pikvm/pikvmgo/internal/ustreamer/memsink"
)

const (
	eventMedia = "media"

	mediaTypeVideo = "video"

	formatJPEG = "jpeg"
	formatH264 = "h264"
)

// App is the media daemon.
type App struct {
	logger *slog.Logger
	srv    *htserver.Server

	sources      map[string]*Source
	mediaChanged chan struct{}

	clientMu sync.Mutex
	clients  map[*htserver.WsSession]*Client
}

// New builds the media application from the resolved configuration.
func New(cfg *config.Section, logger *slog.Logger) (*App, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg == nil {
		return nil, fmt.Errorf("missing configuration")
	}
	mediaCfg := cfg.Section("media")
	if mediaCfg == nil {
		return nil, fmt.Errorf("missing %q section in configuration", "media")
	}
	memsinkCfg := mediaCfg.Section("memsink")

	specs := []struct {
		name   string
		format int
		meta   map[string]any
	}{
		{formatJPEG, ustreamer.FormatJPEG, map[string]any{}},
		{formatH264, ustreamer.FormatH264, map[string]any{}},
	}

	sources := map[string]*Source{}
	for _, spec := range specs {
		var section *config.Section
		if memsinkCfg != nil {
			section = memsinkCfg.Section(spec.name)
		}
		if section == nil || section.String("sink") == "" {
			continue
		}
		opts := memsink.Options{
			Obj:            section.String("sink"),
			LockTimeout:    time.Duration(section.Float("lock_timeout") * float64(time.Second)),
			WaitTimeout:    time.Duration(section.Float("wait_timeout") * float64(time.Second)),
			DropSameFrames: time.Duration(section.Float("drop_same_frames") * float64(time.Second)),
		}
		if err := opts.Validate(); err != nil {
			return nil, fmt.Errorf("media.memsink.%s: %w", spec.name, err)
		}
		optsCopy := opts
		sources[spec.name] = newSource(
			spec.name,
			spec.format,
			spec.meta,
			func() (Reader, error) { return memsink.Open(optsCopy) },
			logger,
		)
	}
	app := newApp(sources, logger)
	if source := sources[formatH264]; source != nil {
		source.profileChanged = func() {
			select {
			case app.mediaChanged <- struct{}{}:
			default:
			}
		}
	}
	return app, nil
}

func newApp(sources map[string]*Source, logger *slog.Logger) *App {
	if logger == nil {
		logger = slog.Default()
	}
	gin.SetMode(gin.ReleaseMode)
	app := &App{
		logger:       logger,
		srv:          htserver.New(nil, logger),
		sources:      sources,
		mediaChanged: make(chan struct{}, 1),
		clients:      map[*htserver.WsSession]*Client{},
	}
	app.registerAPI()
	return app
}

// Server exposes the HTTP/WS server (for tests and advanced wiring).
func (a *App) Server() *htserver.Server { return a.srv }

func (a *App) mediaInfo() map[string]any {
	video := make(map[string]any, len(a.sources))
	for name, source := range a.sources {
		if meta, available := source.metadata(); available {
			video[name] = meta
		}
	}
	return map[string]any{mediaTypeVideo: video}
}

// startStream attaches ws to a source. It also replaces an existing stream,
// which is what the "start" event does when the client switches formats.
func (a *App) startStream(ws *htserver.WsSession, mediaType, format string) bool {
	if mediaType != mediaTypeVideo {
		return false
	}
	source := a.sources[format]
	if source == nil {
		return false
	}

	a.removeClient(ws)
	pure, _ := ws.Kwargs()["pure"].(bool)
	client := newClient(ws, source, pure)

	a.clientMu.Lock()
	a.clients[ws] = client
	a.clientMu.Unlock()
	source.addClient(client)
	go client.run()

	a.logger.Info("streaming", "format", format, "client", fmt.Sprintf("%p", ws))
	return true
}

func (a *App) removeClient(ws *htserver.WsSession) {
	a.clientMu.Lock()
	client := a.clients[ws]
	delete(a.clients, ws)
	a.clientMu.Unlock()
	if client != nil {
		client.src.removeClient(client)
		client.close()
	}
}

func (a *App) requestKeyframe(ws *htserver.WsSession) {
	a.clientMu.Lock()
	client := a.clients[ws]
	a.clientMu.Unlock()
	if client != nil {
		client.src.requestKeyframe()
	}
}

func (a *App) closeAllClients() {
	a.clientMu.Lock()
	clients := make([]*Client, 0, len(a.clients))
	for _, client := range a.clients {
		clients = append(clients, client)
	}
	a.clients = map[*htserver.WsSession]*Client{}
	a.clientMu.Unlock()
	for _, client := range clients {
		client.src.removeClient(client)
		client.close()
	}
}

// Serve runs the HTTP/WS server and all source readers until ctx is cancelled.
func (a *App) Serve(ctx context.Context, cfg htserver.RunConfig) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var readers sync.WaitGroup
	readers.Go(func() { a.sendMediaUpdates(ctx) })
	for _, source := range a.sources {
		readers.Add(1)
		go func(source *Source) {
			defer readers.Done()
			source.run(ctx)
		}(source)
	}

	closed := make(chan struct{})
	go func() {
		defer close(closed)
		<-ctx.Done()
		a.srv.CloseSessions()
	}()

	err := a.srv.Run(ctx, cfg)
	cancel()
	a.srv.CloseSessions()
	a.srv.WaitSessions(2 * time.Second)
	a.closeAllClients()
	<-closed
	readers.Wait()
	return err
}

func (a *App) sendMediaUpdates(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.mediaChanged:
			info := a.mediaInfo()
			var sends sync.WaitGroup
			for _, ws := range a.srv.Sessions() {
				if pure, _ := ws.Kwargs()["pure"].(bool); !pure {
					sends.Go(func() { _ = ws.SendEvent(eventMedia, info) })
				}
			}
			sends.Wait()
		}
	}
}
