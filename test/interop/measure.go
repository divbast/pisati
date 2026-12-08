// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package interop

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"
)

// sampleEvery is the pause between one reading of the containers' memory
// and the next; a reading itself takes about a second.
const sampleEvery = 500 * time.Millisecond

// Sampler reads the memory of the lab's containers again and again, and
// keeps the largest reading of each.
type Sampler struct {
	cancel context.CancelFunc
	done   chan struct{}
	mu     sync.Mutex
	peaks  map[string]uint64
	total  uint64
	err    error
}

// Memory is what the sampling found, in bytes.
type Memory struct {
	// Peak is the largest memory in use that each service's containers
	// were read at.
	Peak map[string]uint64
	// PeakTotal is the largest sum of the memory in use by every
	// container at one reading.
	PeakTotal uint64
}

// StartSampling starts reading the memory of the lab's containers. The
// caller ends it with Stop.
func (l *Lab) StartSampling(ctx context.Context) *Sampler {
	ctx, cancel := context.WithCancel(ctx)
	s := &Sampler{cancel: cancel, done: make(chan struct{}), peaks: map[string]uint64{}}
	go func() {
		defer close(s.done)
		for ctx.Err() == nil {
			readings, err := l.readMemory(ctx)
			s.mu.Lock()
			if err != nil && ctx.Err() == nil && s.err == nil {
				s.err = err
			}
			var sum uint64
			for service, bytes := range readings {
				s.peaks[service] = max(s.peaks[service], bytes)
				sum += bytes
			}
			s.total = max(s.total, sum)
			s.mu.Unlock()
			select {
			case <-ctx.Done():
			case <-time.After(sampleEvery):
			}
		}
	}()
	return s
}

// Stop ends the sampling, and returns what it found, and the first
// reading that failed, if any.
func (s *Sampler) Stop() (Memory, error) {
	s.cancel()
	<-s.done
	s.mu.Lock()
	defer s.mu.Unlock()
	return Memory{Peak: maps.Clone(s.peaks), PeakTotal: s.total}, s.err
}

// statsLine is the part of one line of docker stats --format json that the
// lab reads.
type statsLine struct {
	Name     string `json:"Name"`
	MemUsage string `json:"MemUsage"`
}

// readMemory reads the memory in use of each container of the lab, once,
// by the name of its Compose service.
func (l *Lab) readMemory(ctx context.Context) (map[string]uint64, error) {
	ids, err := l.compose(ctx, "ps", "--quiet")
	if err != nil {
		return nil, err
	}
	args := []string{"stats", "--no-stream", "--format", "json"}
	for id := range strings.FieldsSeq(ids) {
		args = append(args, id)
	}
	if len(args) == 4 {
		return map[string]uint64{}, nil
	}
	out, err := dockerOutput(ctx, l.env, args...)
	if err != nil {
		return nil, err
	}
	readings := map[string]uint64{}
	for line := range strings.Lines(out) {
		var s statsLine
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			return nil, fmt.Errorf("reading docker stats: %w", err)
		}
		used, _, _ := strings.Cut(s.MemUsage, " / ")
		n, err := parseBytes(used)
		if err != nil {
			return nil, err
		}
		readings[l.service(s.Name)] = n
	}
	return readings, nil
}

// service returns the Compose service of the container named name, which
// Compose names project-service-number.
func (l *Lab) service(name string) string {
	rest := strings.TrimPrefix(name, l.project+"-")
	if i := strings.LastIndexByte(rest, '-'); i > 0 {
		return rest[:i]
	}
	return rest
}

// parseBytes reads a size as docker stats prints it, such as 12.5MiB.
func parseBytes(s string) (uint64, error) {
	units := []struct {
		suffix string
		size   float64
	}{
		{"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}, {"kB", 1e3}, {"MB", 1e6}, {"GB", 1e9}, {"B", 1},
	}
	s = strings.TrimSpace(s)
	for _, u := range units {
		if number, ok := strings.CutSuffix(s, u.suffix); ok {
			f, err := strconv.ParseFloat(number, 64)
			if err != nil || f < 0 {
				return 0, fmt.Errorf("reading the size %q: %w", s, err)
			}
			return uint64(f * u.size), nil
		}
	}
	return 0, fmt.Errorf("the size %q has no unit docker stats uses", s)
}
