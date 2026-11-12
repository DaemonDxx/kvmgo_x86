package media

import (
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/htserver"
	"github.com/pikvm/pikvmgo/internal/validators"
)

func boolPtr(value bool) *bool { return &value }

func (a *App) registerAPI() {
	a.srv.AddHTTP("GET", "/", false, false, func(*gin.Context) (any, error) {
		return map[string]any{eventMedia: a.mediaInfo()}, nil
	})

	a.srv.AddWS(htserver.WsOptions{
		Path:         "/ws",
		AuthRequired: boolPtr(false),
		AllowUSC:     boolPtr(false),
		Validate: func(c *gin.Context) error {
			format := strings.TrimSpace(c.Query(mediaTypeVideo))
			if format != "" && a.sources[format] == nil {
				return &validators.Error{Msg: "Unsupported video type"}
			}
			return nil
		},
		Session: func(c *gin.Context) map[string]any {
			format := strings.TrimSpace(c.Query(mediaTypeVideo))
			return map[string]any{
				"pure":   format != "",
				"format": format,
			}
		},
		OnOpen: func(ws *htserver.WsSession) error {
			pure, _ := ws.Kwargs()["pure"].(bool)
			if pure {
				format, _ := ws.Kwargs()["format"].(string)
				if !a.startStream(ws, mediaTypeVideo, format) {
					return fmt.Errorf("unsupported video type: %q", format)
				}
				return nil
			}
			return ws.SendEvent(eventMedia, a.mediaInfo())
		},
		OnClose: func(ws *htserver.WsSession) {
			a.removeClient(ws)
		},
	})

	a.srv.AddWSText("start", func(ws *htserver.WsSession, event map[string]any) error {
		a.startStream(ws, pyString(event["type"]), pyString(event["format"]))
		return nil
	})

	a.srv.AddWSBin(0, func(ws *htserver.WsSession, _ []byte) error {
		pure, _ := ws.Kwargs()["pure"].(bool)
		if pure {
			// Don't spoil the raw frame stream.
			return nil
		}
		return ws.SendBin(255, nil)
	})

	a.srv.AddWSBin(1, func(ws *htserver.WsSession, _ []byte) error {
		a.requestKeyframe(ws)
		return nil
	})
}

func pyString(value any) string {
	switch typed := value.(type) {
	case nil:
		return "None"
	case string:
		return typed
	case bool:
		if typed {
			return "True"
		}
		return "False"
	default:
		return fmt.Sprint(value)
	}
}
