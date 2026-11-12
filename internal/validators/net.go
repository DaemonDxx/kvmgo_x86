package validators

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
)

// IP is valid_ip.
func IP(v4, v6 bool) Coercer {
	return func(arg any) (any, error) {
		s, err := StrippedStringNotEmpty(arg)
		if err != nil {
			return nil, RaiseError(arg, "IP address")
		}
		ip := net.ParseIP(s.(string))
		if ip == nil {
			return nil, RaiseError(arg, "IP address")
		}
		isV4 := ip.To4() != nil
		if isV4 && !v4 || !isV4 && !v6 {
			return nil, RaiseError(arg, "IP address")
		}
		return ip.String(), nil
	}
}

var hostRe = regexp.MustCompile(`^(([a-zA-Z0-9]|[a-zA-Z0-9][a-zA-Z0-9\-]*[a-zA-Z0-9])\.)*([A-Za-z0-9]|[A-Za-z0-9][A-Za-z0-9\-]*[A-Za-z0-9])$`)

// RFC_Host is valid_rfc_host.
func RFC_Host(arg any) (any, error) {
	s, err := StrippedStringNotEmpty(arg)
	if err != nil {
		return nil, RaiseError(arg, "RFC-1123 hostname")
	}
	if !hostRe.MatchString(s.(string)) {
		return nil, RaiseError(arg, "RFC-1123 hostname")
	}
	return s, nil
}

// IPOrHost is valid_ip_or_host.
func IPOrHost(arg any) (any, error) {
	s, err := StrippedStringNotEmpty(arg)
	if err != nil {
		return nil, RaiseError(arg, "IPv4/6 address or RFC-1123 hostname")
	}
	if ip := net.ParseIP(s.(string)); ip != nil {
		return ip.String(), nil
	}
	if hostRe.MatchString(s.(string)) {
		return s, nil
	}
	return nil, RaiseError(arg, "IPv4/6 address or RFC-1123 hostname")
}

// Net is valid_net.
func Net(v4, v6 bool) Coercer {
	return func(arg any) (any, error) {
		s, err := StrippedString(arg)
		if err != nil {
			return nil, err
		}
		raw := s.(string)
		if !strings.Contains(raw, "/") {
			return nil, RaiseError(arg, "IP network")
		}
		_, ipnet, err := net.ParseCIDR(raw)
		if err != nil {
			return nil, RaiseError(arg, "IP network")
		}
		isV4 := ipnet.IP.To4() != nil
		if isV4 && !v4 || !isV4 && !v6 {
			return nil, RaiseError(arg, "IP network")
		}
		return ipnet.String(), nil
	}
}

// Port is valid_port.
func Port(arg any) (any, error) { return number(arg, fptr(0), fptr(65535), true) }

// PortsList is valid_ports_list.
func PortsList(arg any) (any, error) { return stringList(arg, splitRe, Port) }

var macRe = regexp.MustCompile(`^[0-9a-fA-F]{2}(:[0-9a-fA-F]{2}){5}$`)

// MAC is valid_mac.
func MAC(arg any) (any, error) {
	s, err := StrippedStringNotEmpty(arg)
	if err != nil {
		return nil, RaiseError(arg, "MAC address")
	}
	if !macRe.MatchString(s.(string)) {
		return nil, RaiseError(arg, "MAC address")
	}
	return strings.ToLower(s.(string)), nil
}

// SSLCiphers validates a non-empty cipher string.
// Note: full OpenSSL cipher validation is not available without cgo; this
// mirrors the "not empty" part of valid_ssl_ciphers.
func SSLCiphers(arg any) (any, error) {
	s, err := StrippedStringNotEmpty(arg)
	if err != nil {
		return nil, RaiseError(arg, "SSL ciphers")
	}
	return s, nil
}

// --- hardware ---

// TTYSpeed is valid_tty_speed.
func TTYSpeed(arg any) (any, error) {
	n, err := number(arg, nil, nil, true)
	if err != nil {
		return nil, RaiseError(arg, "TTY speed")
	}
	switch n.(int) {
	case 1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200:
		return n, nil
	}
	return nil, RaiseError(arg, "TTY speed")
}

// GPIOPin is valid_gpio_pin.
func GPIOPin(arg any) (any, error) { return number(arg, fptr(0), nil, true) }

// GPIOPinOptional is valid_gpio_pin_optional.
func GPIOPinOptional(arg any) (any, error) { return number(arg, fptr(-1), nil, true) }

// OTGID is valid_otg_id.
func OTGID(arg any) (any, error) { return number(arg, fptr(0), fptr(65535), true) }

// OTGEthernet is valid_otg_ethernet.
func OTGEthernet(arg any) (any, error) {
	return checkStringInList(arg, "OTG Ethernet driver", []string{"ecm", "eem", "ncm", "rndis", "rndis5"}, true)
}

// OTGSerial is valid_otg_serial.
func OTGSerial(arg any) (any, error) {
	return checkStringInList(arg, "OTG Serial driver", []string{"acm", "gser"}, true)
}

// --- kvm ---

// ATXPowerAction is valid_atx_power_action.
func ATXPowerAction(arg any) (any, error) {
	return checkStringInList(arg, "ATX power action", []string{"on", "off", "off_hard", "reset_hard"}, true)
}

// ATXButton is valid_atx_button.
func ATXButton(arg any) (any, error) {
	return checkStringInList(arg, "ATX button", []string{"power", "power_long", "reset"}, true)
}

// StreamQuality is valid_stream_quality.
func StreamQuality(arg any) (any, error) { return number(arg, fptr(1), fptr(100), true) }

// StreamFPS is valid_stream_fps.
func StreamFPS(arg any) (any, error) { return number(arg, fptr(0), fptr(120), true) }

// StreamResolution is valid_stream_resolution.
func StreamResolution(arg any) (any, error) {
	s, err := StrippedStringNotEmpty(arg)
	if err != nil {
		return nil, RaiseError(arg, "stream resolution")
	}
	parts := strings.Split(s.(string), "x")
	if len(parts) != 2 {
		return nil, RaiseError(arg, "stream resolution")
	}
	w, err := strconv.Atoi(parts[0])
	if err != nil || w < 1 {
		return nil, RaiseError(arg, "stream resolution (width)")
	}
	h, err := strconv.Atoi(parts[1])
	if err != nil || h < 1 {
		return nil, RaiseError(arg, "stream resolution (height)")
	}
	return fmt.Sprintf("%dx%d", w, h), nil
}

// StreamH264Bitrate is valid_stream_h264_bitrate.
func StreamH264Bitrate(arg any) (any, error) { return number(arg, fptr(25), fptr(20000), true) }

// StreamH264GOP is valid_stream_h264_gop.
func StreamH264GOP(arg any) (any, error) { return number(arg, fptr(0), fptr(60), true) }

// LogSeek is valid_log_seek.
func LogSeek(arg any) (any, error) { return number(arg, fptr(0), nil, true) }

// Alert is valid_alert.
func Alert(arg any) (any, error) {
	return checkReMatch(arg, "alert", `^[a-z_][a-z0-9_-]*$`, true, false, false)
}

// InfoFields is valid_info_fields.
func InfoFields(variants []string) Coercer {
	return func(arg any) (any, error) {
		items, err := stringList(arg, splitRe, nil)
		if err != nil {
			return nil, err
		}
		out := make([]any, 0, len(items))
		for _, item := range items {
			val, err := checkStringInList(item, "info field", variants, true)
			if err != nil {
				return nil, err
			}
			out = append(out, val)
		}
		return out, nil
	}
}
