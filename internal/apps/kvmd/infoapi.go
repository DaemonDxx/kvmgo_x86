package kvmd

import (
	"sort"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/apps/kvmd/info"
	"github.com/pikvm/pikvmgo/internal/htserver"
	"github.com/pikvm/pikvmgo/internal/validators"
)

// InfoApi implements GET /info.
type InfoApi struct {
	im *info.InfoManager
}

func newInfoApi(im *info.InfoManager) *InfoApi {
	return &InfoApi{im: im}
}

func (api *InfoApi) register(srv *htserver.Server) {
	srv.AddHTTP("GET", "/info", true, true, api.stateHandler)
}

func (api *InfoApi) stateHandler(c *gin.Context) (any, error) {
	legacy := true
	if value, ok := c.GetQuery("legacy"); ok {
		parsed, err := validators.Bool(value)
		if err != nil {
			return nil, err
		}
		legacy = parsed.(bool)
	}

	available := api.im.Fields()
	if legacy {
		available = append(available, "hw")
	}
	defaultFields := append([]string(nil), available...)
	if legacy {
		defaultFields = removeString(defaultFields, "health")
	}
	sort.Strings(defaultFields)

	query := c.Query("fields")
	if !hasQuery(c, "fields") {
		query = strings.Join(defaultFields, ",")
	}
	parsed, err := validators.InfoFields(available)(query)
	if err != nil {
		return nil, err
	}
	fields := make([]string, 0, len(parsed.([]any)))
	for _, item := range parsed.([]any) {
		fields = append(fields, item.(string))
	}
	if len(fields) == 0 {
		// Python uses `valid_info_fields(...) or available`: an empty fields
		// query means "all available", not an empty result.
		fields = append(fields, available...)
	}

	if legacy {
		return api.im.GetStateLegacy(fields), nil
	}
	return api.im.GetState(fields), nil
}

func hasQuery(c *gin.Context, key string) bool {
	_, ok := c.GetQuery(key)
	return ok
}

func removeString(items []string, unwanted string) []string {
	out := items[:0]
	for _, item := range items {
		if item != unwanted {
			out = append(out, item)
		}
	}
	return out
}
