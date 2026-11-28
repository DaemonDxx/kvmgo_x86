//go:build linux

package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/pikvm/pikvmgo/internal/ustreamer"
	"github.com/pikvm/pikvmgo/internal/ustreamer/memsink"
)

func publishPackets(ctx context.Context, packetInfo, data io.Reader, metadata <-chan memsink.Frame, sink *memsink.Writer, cfg encoderConfig) error {
	info := bufio.NewScanner(packetInfo)
	distanceFromIDR := 0
	var parameterSets h264Parameters
	for info.Scan() {
		line := info.Text()
		if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.SplitN(line, ",", 6)
		if len(fields) != 6 {
			return fmt.Errorf("invalid FFmpeg packet description: %q", line)
		}
		size, err := strconv.Atoi(strings.TrimSpace(fields[4]))
		if err != nil || size <= 0 || size > memsink.DataSizeH264 {
			return fmt.Errorf("invalid FFmpeg packet size: %q", fields[4])
		}
		packet := make([]byte, size)
		if _, err := io.ReadFull(data, packet); err != nil {
			return err
		}
		packet, isIDR, err := parameterSets.prepare(packet)
		if err != nil {
			return err
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case frame := <-metadata:
			if isIDR {
				distanceFromIDR = 0
			} else {
				distanceFromIDR++
			}
			frame.Width, frame.Height = cfg.width, cfg.height
			frame.Format, frame.Key, frame.GOP = ustreamer.FormatH264, isIDR, distanceFromIDR
			frame.Data = packet
			if err := sink.Publish(&frame); err != nil {
				return err
			}
		}
	}
	return info.Err()
}

type h264Parameters struct {
	sps []byte
	pps []byte
}

// prepare recognizes Annex B IDRs and ensures every IDR is independently
// decodable, including on encoders that emit SPS/PPS only at startup.
func (p *h264Parameters) prepare(data []byte) ([]byte, bool, error) {
	startCode := []byte{0, 0, 1}
	start := bytes.Index(data, startCode)
	if start < 0 {
		return nil, false, fmt.Errorf("FFmpeg packet is missing Annex B start code")
	}
	var idr, hasSPS, hasPPS bool
	for start+len(startCode) < len(data) {
		header := start + len(startCode)
		next := bytes.Index(data[header:], startCode)
		end := len(data)
		if next >= 0 {
			end = header + next
		}
		switch data[header] & 0x1f {
		case 5:
			idr = true
		case 7:
			p.sps, hasSPS = bytes.Clone(data[start:end]), true
		case 8:
			p.pps, hasPPS = bytes.Clone(data[start:end]), true
		}
		start = end
	}
	if idr && (!hasSPS || !hasPPS) {
		if len(p.sps) == 0 || len(p.pps) == 0 {
			return nil, false, fmt.Errorf("FFmpeg IDR is missing SPS/PPS")
		}
		packet := make([]byte, 0, len(p.sps)+len(p.pps)+len(data))
		packet = append(packet, p.sps...)
		packet = append(packet, p.pps...)
		data = append(packet, data...)
	}
	return data, idr, nil
}
