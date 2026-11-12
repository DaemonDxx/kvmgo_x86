package htserver

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// DefaultAccessLogFormat mirrors the default kvmd.server.access_log_format
// from kvmd/apps/_scheme.py. It is used until RunConfig overrides it.
const DefaultAccessLogFormat = "[%P / %{X-Real-IP}i] '%r' => %s; size=%b ---" +
	" referer='%{Referer}i'; user_agent='%{User-Agent}i'"

type accessLogKind int

const (
	accessLogLiteral accessLogKind = iota
	accessLogRemoteAddr
	accessLogTime
	accessLogProcess
	accessLogRequestLine
	accessLogStatus
	accessLogSize
	accessLogRequestTime
	accessLogRequestTimeFrac
	accessLogRequestTimeMicro
	accessLogRequestHeader
	accessLogResponseHeader
	accessLogEnv
)

type accessLogPart struct {
	kind accessLogKind
	text string
	key  string
}

// accessLogger renders an aiohttp.AccessLogger-compatible log line.
//
// Supported directives are %% %a %t %P %r %s %b %T %Tf %D %{X}i %{X}o
// %{X}e. Unknown directives are printed verbatim, like aiohttp does.
type accessLogger struct {
	format string
	parts  []accessLogPart
}

func newAccessLogger(format string) *accessLogger {
	return &accessLogger{format: format, parts: parseAccessLogFormat(format)}
}

func parseAccessLogFormat(format string) []accessLogPart {
	parts := make([]accessLogPart, 0, 16)
	literal := func(text string) {
		if text == "" {
			return
		}
		if len(parts) > 0 && parts[len(parts)-1].kind == accessLogLiteral {
			parts[len(parts)-1].text += text
			return
		}
		parts = append(parts, accessLogPart{kind: accessLogLiteral, text: text})
	}

	for i := 0; i < len(format); {
		if format[i] != '%' {
			next := strings.IndexByte(format[i:], '%')
			if next < 0 {
				literal(format[i:])
				break
			}
			literal(format[i : i+next])
			i += next
			continue
		}
		if i+1 >= len(format) {
			literal("%")
			break
		}

		switch format[i+1] {
		case '%':
			literal("%")
			i += 2
		case '{':
			end := strings.IndexByte(format[i+2:], '}')
			if end < 0 {
				literal("%")
				i++
				continue
			}
			end += i + 2
			key := format[i+2 : end]
			if end+1 >= len(format) {
				literal(format[i : end+1])
				i = end + 1
				continue
			}
			switch format[end+1] {
			case 'i':
				parts = append(parts, accessLogPart{kind: accessLogRequestHeader, key: key})
			case 'o':
				parts = append(parts, accessLogPart{kind: accessLogResponseHeader, key: key})
			case 'e':
				parts = append(parts, accessLogPart{kind: accessLogEnv, key: key})
			default:
				literal(format[i : end+2])
			}
			i = end + 2
		case 'a':
			parts = append(parts, accessLogPart{kind: accessLogRemoteAddr})
			i += 2
		case 't':
			parts = append(parts, accessLogPart{kind: accessLogTime})
			i += 2
		case 'P':
			parts = append(parts, accessLogPart{kind: accessLogProcess})
			i += 2
		case 'r':
			parts = append(parts, accessLogPart{kind: accessLogRequestLine})
			i += 2
		case 's':
			parts = append(parts, accessLogPart{kind: accessLogStatus})
			i += 2
		case 'b':
			parts = append(parts, accessLogPart{kind: accessLogSize})
			i += 2
		case 'T':
			if i+2 < len(format) && format[i+2] == 'f' {
				parts = append(parts, accessLogPart{kind: accessLogRequestTimeFrac})
				i += 3
			} else {
				parts = append(parts, accessLogPart{kind: accessLogRequestTime})
				i += 2
			}
		case 'D':
			parts = append(parts, accessLogPart{kind: accessLogRequestTimeMicro})
			i += 2
		default:
			literal(format[i : i+2])
			i += 2
		}
	}
	return parts
}

func (l *accessLogger) render(
	req *http.Request,
	status int,
	size int,
	headers http.Header,
	start time.Time,
	elapsed time.Duration,
) string {
	if l == nil {
		return ""
	}
	var out strings.Builder
	for _, part := range l.parts {
		switch part.kind {
		case accessLogLiteral:
			out.WriteString(part.text)
		case accessLogRemoteAddr:
			out.WriteString(accessLogRemoteAddress(req))
		case accessLogTime:
			out.WriteByte('[')
			out.WriteString(start.Format("02/Jan/2006:15:04:05 -0700"))
			out.WriteByte(']')
		case accessLogProcess:
			if req != nil {
				if info := RequestAuthInfo(req); info != "" {
					out.WriteString(info)
					break
				}
			}
			out.WriteString("-")
		case accessLogRequestLine:
			if req == nil {
				out.WriteString("-")
				break
			}
			proto := req.Proto
			if proto == "" {
				proto = "HTTP/1.1"
			}
			out.WriteString(req.Method)
			out.WriteByte(' ')
			out.WriteString(req.URL.RequestURI())
			out.WriteByte(' ')
			out.WriteString(proto)
		case accessLogStatus:
			out.WriteString(strconv.Itoa(status))
		case accessLogSize:
			out.WriteString(strconv.Itoa(size))
		case accessLogRequestTime:
			out.WriteString(strconv.FormatInt(int64(math.Round(elapsed.Seconds())), 10))
		case accessLogRequestTimeFrac:
			out.WriteString(fmt.Sprintf("%06f", elapsed.Seconds()))
		case accessLogRequestTimeMicro:
			out.WriteString(strconv.FormatInt(int64(math.Round(elapsed.Seconds()*1000000)), 10))
		case accessLogRequestHeader:
			out.WriteString(headerValue(reqHeaders(req), part.key))
		case accessLogResponseHeader:
			out.WriteString(headerValue(headers, part.key))
		case accessLogEnv:
			value := os.Getenv(part.key)
			if value == "" {
				value = "-"
			}
			out.WriteString(value)
		}
	}
	return out.String()
}

func reqHeaders(req *http.Request) http.Header {
	if req == nil {
		return nil
	}
	return req.Header
}

func headerValue(headers http.Header, key string) string {
	if headers == nil {
		return "-"
	}
	value := headers.Get(key)
	if value == "" {
		return "-"
	}
	return value
}

func accessLogRemoteAddress(req *http.Request) string {
	if req == nil {
		return "-"
	}
	// aiohttp reports an empty remote address for Unix-socket clients.
	if conn, ok := req.Context().Value(connContextKey{}).(net.Conn); ok {
		if _, isUnix := conn.(*net.UnixConn); isUnix {
			return ""
		}
	}
	if host, _, err := net.SplitHostPort(req.RemoteAddr); err == nil {
		if host == "" || host == "@" {
			return ""
		}
		return host
	}
	if req.RemoteAddr == "@" {
		return ""
	}
	return req.RemoteAddr
}
