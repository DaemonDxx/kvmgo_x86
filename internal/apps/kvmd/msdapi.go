package kvmd

import (
	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/plugins/msd"
	"github.com/pikvm/pikvmgo/internal/validators"
)

type msdAPI struct {
	msd msd.BaseMsd
}

func (a *App) registerMSDAPI() {
	api := &msdAPI{msd: a.msd}
	srv := a.srv
	const authRequired = true
	const allowUSC = true

	srv.AddHTTP("GET", "/msd", authRequired, allowUSC, func(*gin.Context) (any, error) {
		return api.msd.GetState(), nil
	})
	srv.AddHTTP("POST", "/msd/set_params", authRequired, allowUSC, api.setParams)
	srv.AddHTTP("POST", "/msd/set_connected", authRequired, allowUSC, api.setConnected)
	srv.AddHTTP("POST", "/msd/remove", authRequired, allowUSC, api.remove)
	srv.AddHTTP("POST", "/msd/reset", authRequired, allowUSC, api.reset)

	// With the disabled backend ReadImage/WriteImage return MsdDisabledError
	// before any streaming starts. Real streaming will arrive with msd/otg.
	srv.AddHTTP("GET", "/msd/read", authRequired, allowUSC, api.read)
	srv.AddHTTP("POST", "/msd/write", authRequired, allowUSC, api.write)
	srv.AddHTTP("POST", "/msd/write_remote", authRequired, allowUSC, api.writeRemote)
}

func (api *msdAPI) setParams(c *gin.Context) (any, error) {
	query := c.Request.URL.Query()
	params := msd.SetParams{}
	remote := map[string]any{}
	for key, values := range query {
		if len(values) > 0 {
			remote[key] = values[len(values)-1]
		}
	}

	if value, ok := query["image"]; ok && len(value) > 0 {
		parsed, err := validators.StrippedString(value[len(value)-1])
		if err != nil {
			return nil, err
		}
		image := parsed.(string)
		delete(remote, "image")
		if api.msd.IsRemoteURL(image) {
			params.RemoteURL = &image
		} else {
			name, err := validators.MsdImageName(true)(image)
			if err != nil {
				return nil, err
			}
			parsedName := name.(string)
			params.Name = &parsedName
		}
	}

	for _, item := range []struct {
		key    string
		target **bool
	}{
		{"guess", &params.Guess},
		{"cdrom", &params.CDROM},
		{"rw", &params.RW},
	} {
		value, ok := query[item.key]
		if !ok || len(value) == 0 {
			continue
		}
		parsed, err := validators.Bool(value[len(value)-1])
		if err != nil {
			return nil, err
		}
		flag := parsed.(bool)
		*item.target = &flag
		delete(remote, item.key)
	}

	params.RemoteParams = remote
	if err := api.msd.SetParams(params); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

func (api *msdAPI) setConnected(c *gin.Context) (any, error) {
	parsed, err := validators.Bool(c.Query("connected"))
	if err != nil {
		return nil, err
	}
	if err := api.msd.SetConnected(parsed.(bool)); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

func (api *msdAPI) remove(c *gin.Context) (any, error) {
	name, err := validators.MsdImageName(false)(c.Query("image"))
	if err != nil {
		return nil, err
	}
	if err := api.msd.Remove(name.(string)); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

func (api *msdAPI) reset(*gin.Context) (any, error) {
	if err := api.msd.Reset(); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

func (api *msdAPI) read(c *gin.Context) (any, error) {
	name, err := validators.MsdImageName(false)(c.Query("image"))
	if err != nil {
		return nil, err
	}
	if _, err := msdCompression(c.Query("compress")); err != nil {
		return nil, err
	}
	_, err = api.msd.ReadImage(name.(string))
	if err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

func (api *msdAPI) write(c *gin.Context) (any, error) {
	prefix := c.Query("prefix") + "/"
	name, err := validators.MsdImageName(false)(prefix + c.Query("image"))
	if err != nil {
		return nil, err
	}
	size, err := validators.IntF0(int(c.Request.ContentLength))
	if err != nil {
		return nil, err
	}
	activate, err := msdBool(c, "activate", false)
	if err != nil {
		return nil, err
	}
	removeIncomplete, err := msdBool(c, "remove_incomplete", false)
	if err != nil {
		return nil, err
	}
	if _, err := api.msd.WriteImage(name.(string), size.(int), activate, removeIncomplete); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

func (api *msdAPI) writeRemote(c *gin.Context) (any, error) {
	if _, err := validators.URL(c.Query("url")); err != nil {
		return nil, err
	}
	insecure, err := msdBool(c, "insecure", false)
	if err != nil {
		return nil, err
	}
	if _, err := msdBool(c, "verify", !insecure); err != nil {
		return nil, err
	}
	if _, err := msdFloat(c, "timeout", 10.0); err != nil {
		return nil, err
	}
	activate, err := msdBool(c, "activate", false)
	if err != nil {
		return nil, err
	}
	removeIncomplete, err := msdBool(c, "remove_incomplete", false)
	if err != nil {
		return nil, err
	}

	prefix := c.Query("prefix") + "/"
	name, err := validators.MsdImageName(false)(prefix + c.Query("image"))
	if err != nil {
		return nil, err
	}
	// The disabled backend never downloads the URL; it fails in WriteImage
	// exactly where the real backend would start writing the image.
	if _, err := api.msd.WriteImage(name.(string), 0, activate, removeIncomplete); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

func msdCompression(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	parsed, err := validators.StringInList("Compression mode", []string{"none", "lzma", "zstd"})(value)
	if err != nil {
		return "", err
	}
	return parsed.(string), nil
}

func msdBool(c *gin.Context, key string, def bool) (bool, error) {
	value, ok := c.GetQuery(key)
	if !ok {
		return def, nil
	}
	parsed, err := validators.Bool(value)
	if err != nil {
		return false, err
	}
	return parsed.(bool), nil
}

func msdFloat(c *gin.Context, key string, def float64) (float64, error) {
	value, ok := c.GetQuery(key)
	if !ok {
		return def, nil
	}
	parsed, err := validators.FloatF01(value)
	if err != nil {
		return 0, err
	}
	return parsed.(float64), nil
}
