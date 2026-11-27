package kvmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

// s6LogPosition tracks an inode so following a log won't replay it when s6
// renames current to previous and then to a timestamped archive.
type s6LogPosition struct {
	info   os.FileInfo
	offset int64
	scan   uint64
}

func pollS6Log(ctx context.Context, dir string, seek int, follow bool) (<-chan Record, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("open s6 log directory: %w", err)
	}

	var since time.Time
	if seek > 0 {
		now := time.Now()
		since = time.Unix(now.Unix()-int64(seek), int64(now.Nanosecond()))
	}
	out := make(chan Record)
	go func() {
		defer close(out)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()

		var positions []s6LogPosition
		for scan := uint64(1); ; scan++ {
			next, err := readS6Logs(ctx, dir, entries, positions, scan, since, out)
			if err != nil {
				if ctx.Err() == nil {
					slog.Warn("s6 log reader failed", "err", err)
				}
				return
			}
			if !follow {
				return
			}
			positions = next
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			entries, err = os.ReadDir(dir)
			if err != nil {
				slog.Warn("s6 log reader failed", "err", err)
				return
			}
		}
	}()
	return out, nil
}

func readS6Logs(
	ctx context.Context, dir string, entries []os.DirEntry,
	old []s6LogPosition, scan uint64, since time.Time, out chan<- Record,
) ([]s6LogPosition, error) {
	// ReadDir sorts archive names by their rotation timestamp. The two files
	// that aren't archived yet come after them, with current the newest.
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if len(name) == 27 && name[0] == '@' && (strings.HasSuffix(name, ".s") || strings.HasSuffix(name, ".u")) &&
			entry.Type().IsRegular() {
			names = append(names, name)
		}
	}
	names = append(names, "previous", "current")
	positions := make([]s6LogPosition, 0, len(names))
	prior := old
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pos, err := readS6Log(ctx, filepath.Join(dir, name), old, since, out)
		if errors.Is(err, os.ErrNotExist) {
			continue // May have been renamed or pruned during rotation.
		}
		if err != nil {
			return nil, err
		}
		if pos.info != nil {
			pos.scan = scan
			// A rotation can make an already opened file visible under a
			// second name during the same scan.
			positions = append(positions, pos)
			old = append(old, pos)
		}
	}
	for _, pos := range prior {
		// If a file rotated after ReadDir, it can be absent for one pass.
		// Retain its offset until the next scan so it isn't replayed.
		if scan-pos.scan == 1 && !slices.ContainsFunc(positions, func(p s6LogPosition) bool {
			return os.SameFile(pos.info, p.info)
		}) {
			positions = append(positions, pos)
		}
	}
	return positions, nil
}

func readS6Log(ctx context.Context, path string, old []s6LogPosition, since time.Time, out chan<- Record) (s6LogPosition, error) {
	file, err := os.Open(path)
	if err != nil {
		return s6LogPosition{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return s6LogPosition{}, err
	}
	pos := s6LogPosition{info: info}
	for i := len(old) - 1; i >= 0; i-- {
		if prior := old[i]; os.SameFile(info, prior.info) && prior.offset <= info.Size() {
			pos.offset = prior.offset
			break
		}
	}

	// Bound this read to the size at open. A following request reads the next
	// batch on its next poll, without emitting a partial line at the boundary.
	reader := bufio.NewReader(io.NewSectionReader(file, pos.offset, info.Size()-pos.offset))
	for {
		line, err := reader.ReadString('\n')
		if errors.Is(err, io.EOF) {
			return pos, nil
		}
		if err != nil {
			return s6LogPosition{}, err
		}
		pos.offset += int64(len(line))
		record, ok := parseS6Record(line)
		if !ok || record.DT.Before(since) {
			continue
		}
		select {
		case out <- record:
		case <-ctx.Done():
			return s6LogPosition{}, ctx.Err()
		}
	}
}

func parseS6Record(line string) (Record, bool) {
	stamp, rest, ok := strings.Cut(line, "  ")
	if !ok {
		return Record{}, false
	}
	service, msg, ok := strings.Cut(rest, " ")
	if !ok {
		return Record{}, false
	}
	dt, err := time.ParseInLocation("2006-01-02 15:04:05", stamp, time.Local)
	if err != nil {
		return Record{}, false
	}
	return Record{DT: dt, Service: service, Msg: strings.TrimRightFunc(msg, unicode.IsSpace)}, true
}
