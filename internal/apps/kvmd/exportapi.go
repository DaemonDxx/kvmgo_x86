package kvmd

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/apps/kvmd/info"
	"github.com/pikvm/pikvmgo/internal/plugins/atx"
)

// exportAPI implements GET /export/prometheus/metrics.
//
// The endpoint is registered like any other route: kvmd.prometheus.auth.enabled
// controls whether the auth manager treats it as unauthenticated (the login
// helper already knows this path).
type exportAPI struct {
	info *info.InfoManager
	atx  atx.BaseAtx
}

func (a *App) registerExportAPI() {
	api := &exportAPI{info: a.info, atx: a.atx}
	a.srv.AddRaw("GET", "/export/prometheus/metrics", true, true, api.metrics)
}

func (api *exportAPI) metrics(c *gin.Context) error {
	atxState := api.atx.GetState()
	infoState := api.info.GetState([]string{"health", "fan"})
	text := buildPrometheusMetrics(atxState, infoState)
	c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(text))
	return nil
}

// buildPrometheusMetrics renders the atx and info states as Prometheus gauge
// rows. It mirrors ExportApi from kvmd/apps/kvmd/api/export.py, except that
// user GPIO metrics are omitted (ugpio is out of scope).
func buildPrometheusMetrics(atxState, infoState map[string]any) string {
	var rows []string

	appendPrometheusRows(&rows, atxState["enabled"], "pikvm_atx_enabled")
	if leds, ok := atxState["leds"].(map[string]any); ok {
		appendPrometheusRows(&rows, leds["power"], "pikvm_atx_power")
	}

	appendPrometheusRows(&rows, infoState["health"], "pikvm_hw")
	appendPrometheusRows(&rows, infoState["fan"], "pikvm_fan")

	return strings.Join(rows, "\n")
}

func appendPrometheusRows(rows *[]string, value any, path string) {
	switch typed := value.(type) {
	case bool:
		appendPrometheusGauge(rows, path, strconv.Itoa(boolToInt(typed)))
	case int:
		appendPrometheusGauge(rows, path, strconv.Itoa(typed))
	case int64:
		appendPrometheusGauge(rows, path, strconv.FormatInt(typed, 10))
	case float32:
		appendPrometheusGauge(rows, path, prometheusFloat(float64(typed)))
	case float64:
		appendPrometheusGauge(rows, path, prometheusFloat(typed))
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			subPath := path + "_" + key
			if key == "parsed_flags" {
				subPath = path
			}
			appendPrometheusRows(rows, typed[key], subPath)
		}
	}
}

func appendPrometheusGauge(rows *[]string, path, value string) {
	*rows = append(*rows, "# TYPE "+path+" gauge", path+" "+value, "")
}

func prometheusFloat(value float64) string {
	text := strconv.FormatFloat(value, 'g', -1, 64)
	if !strings.ContainsAny(text, ".eE") {
		text += ".0"
	}
	return text
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
