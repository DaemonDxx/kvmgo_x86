package kvmd

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/htserver"
	"github.com/pikvm/pikvmgo/internal/validators"
)

// logAPI implements GET /log.
type logAPI struct {
	reader *LogReader
}

func (a *App) registerLogAPI() {
	api := &logAPI{reader: a.logReader}
	api.register(a.srv)
}

func (api *logAPI) register(srv *htserver.Server) {
	srv.AddRaw("GET", "/log", true, true, api.stream)
}

func (api *logAPI) stream(c *gin.Context) error {
	if api.reader == nil {
		return &LogReaderDisabledError{}
	}

	seek, err := queryInt(c, "seek", 0, validators.LogSeek)
	if err != nil {
		return err
	}
	follow, err := queryBool(c, "follow")
	if err != nil {
		return err
	}

	records, err := api.reader.PollLog(c.Request.Context(), seek, follow)
	if err != nil {
		return &htserver.HTTPError{
			Msg:    fmt.Sprintf("LogReader error: %v", err),
			Status: http.StatusInternalServerError,
			Name:   "LogReaderError",
		}
	}

	c.Header("Content-Type", "text/plain")
	c.Status(http.StatusOK)
	flusher, _ := c.Writer.(http.Flusher)
	if follow && flusher != nil {
		// Let the client establish the stream even when there is no history.
		flusher.Flush()
	}
	for record := range records {
		if _, err := fmt.Fprintf(c.Writer, "[%s %s] --- %s\r\n",
			record.DT.Format("2006-01-02 15:04:05"),
			record.Service,
			record.Msg,
		); err != nil {
			return nil // The client disconnected or the stream became unwritable.
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
	return nil
}
