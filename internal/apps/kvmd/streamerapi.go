package kvmd

import (
	"reflect"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/apps/kvmd/streamer"
	"github.com/pikvm/pikvmgo/internal/htserver"
	"github.com/pikvm/pikvmgo/internal/validators"
)

type streamerQualityNotSupportedError struct{}

func (streamerQualityNotSupportedError) Error() string {
	return "This streamer does not support quality settings"
}

func (streamerQualityNotSupportedError) ErrorName() string {
	return "StreamerQualityNotSupported"
}

type streamerResolutionNotSupportedError struct{}

func (streamerResolutionNotSupportedError) Error() string {
	return "This streamer does not support resolution settings"
}

func (streamerResolutionNotSupportedError) ErrorName() string {
	return "StreamerResolutionNotSupported"
}

type streamerH264NotSupportedError struct{}

func (streamerH264NotSupportedError) Error() string {
	return "This streamer does not support H264"
}

func (streamerH264NotSupportedError) ErrorName() string {
	return "StreamerH264NotSupported"
}

// StreamerApi implements /streamer and /streamer/*.
type StreamerApi struct {
	app      *App
	streamer *streamer.Streamer
}

func newStreamerApi(app *App) *StreamerApi {
	return &StreamerApi{app: app, streamer: app.streamer}
}

func (a *App) registerStreamerAPI() {
	newStreamerApi(a).register(a.srv)
}

func (api *StreamerApi) register(srv *htserver.Server) {
	srv.AddHTTP("GET", "/streamer", true, true, api.state)
	srv.AddRaw("GET", "/streamer/snapshot", true, true, api.takeSnapshot)
	srv.AddHTTP("DELETE", "/streamer/snapshot", true, true, api.removeSnapshot)
	srv.AddHTTP("POST", "/streamer/set_params", true, true, api.setParams)
	srv.AddHTTP("POST", "/streamer/reset", true, true, api.reset)
}

func (api *StreamerApi) state(c *gin.Context) (any, error) {
	return api.streamer.GetState(c.Request.Context()), nil
}

func (api *StreamerApi) takeSnapshot(c *gin.Context) error {
	save, err := queryBool(c, "save")
	if err != nil {
		return err
	}
	load, err := queryBool(c, "load")
	if err != nil {
		return err
	}
	allowOffline, err := queryBool(c, "allow_offline")
	if err != nil {
		return err
	}

	snapshot, err := api.streamer.TakeSnapshot(c.Request.Context(), save, load, allowOffline)
	if err != nil || snapshot == nil {
		return htserver.ErrUnavailable
	}

	preview, err := queryBool(c, "preview")
	if err != nil {
		return err
	}

	data := snapshot.Data
	if preview {
		maxWidth, err := queryInt(c, "preview_max_width", 0, validators.IntF0)
		if err != nil {
			return err
		}
		maxHeight, err := queryInt(c, "preview_max_height", 0, validators.IntF0)
		if err != nil {
			return err
		}
		quality, err := queryInt(c, "preview_quality", 80, validators.StreamQuality)
		if err != nil {
			return err
		}
		data, err = snapshot.MakePreview(maxWidth, maxHeight, quality)
		if err != nil {
			return err
		}
	}

	for name, values := range snapshot.Headers {
		c.Writer.Header()[name] = append([]string(nil), values...)
	}
	c.Data(200, "image/jpeg", data)
	return nil
}

func (api *StreamerApi) removeSnapshot(*gin.Context) (any, error) {
	api.streamer.RemoveSnapshot()
	return map[string]any{}, nil
}

func (api *StreamerApi) setParams(c *gin.Context) (any, error) {
	current := api.streamer.GetParams()
	pending := map[string]any{}

	specs := []struct {
		name        string
		validate    validators.Coercer
		unsupported error
	}{
		{"quality", validators.StreamQuality, streamerQualityNotSupportedError{}},
		{"desired_fps", validators.StreamFPS, nil},
		{"resolution", validators.StreamResolution, streamerResolutionNotSupportedError{}},
		{"h264_bitrate", validators.StreamH264Bitrate, streamerH264NotSupportedError{}},
		{"h264_gop", validators.StreamH264GOP, streamerH264NotSupportedError{}},
	}
	for _, spec := range specs {
		value := c.Query(spec.name)
		if value == "" {
			continue
		}
		if _, supported := current[spec.name]; !supported {
			if spec.unsupported != nil {
				return nil, spec.unsupported
			}
			continue
		}
		parsed, err := spec.validate(value)
		if err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(current[spec.name], parsed) {
			pending[spec.name] = parsed
		}
	}

	api.app.addNewStreamerParams(pending)
	return map[string]any{}, nil
}

func (api *StreamerApi) reset(*gin.Context) (any, error) {
	api.app.requestStreamerReset()
	return map[string]any{}, nil
}

func queryBool(c *gin.Context, key string) (bool, error) {
	value, ok := c.GetQuery(key)
	if !ok {
		return false, nil
	}
	parsed, err := validators.Bool(value)
	if err != nil {
		return false, err
	}
	return parsed.(bool), nil
}

func queryInt(c *gin.Context, key string, def int, validate validators.Coercer) (int, error) {
	value, ok := c.GetQuery(key)
	if !ok {
		return def, nil
	}
	parsed, err := validate(value)
	if err != nil {
		return 0, err
	}
	return parsed.(int), nil
}
