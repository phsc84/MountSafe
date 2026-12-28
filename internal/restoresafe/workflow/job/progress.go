package job

import (
	"sync/atomic"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// StartProgressTracking launches a goroutine that logs the I/O progress of a
// stream at regular intervals; label names what Out counts ("encrypted").
// Pass log=nil to suppress output (the goroutine still runs so that the
// channels stay in sync). The returned stop function must be called exactly
// once; defer it at the call site.
func StartProgressTracking(log *logging.Logger, directoryName, label string, c fsx.StreamCounters) func() {
	s := streamProgress{log: log, name: directoryName, label: label, c: c}
	progressDone := make(chan struct{})
	progressStopped := make(chan struct{})
	go func() {
		s.untilDone(progressDone)
		close(progressStopped)
	}()
	return func() {
		close(progressDone)
		<-progressStopped
	}
}

const (
	progressLogInterval = 2 * time.Second
	stallWarnAfter      = 10 * time.Second
)

// streamProgress logs the I/O progress of one stream.
type streamProgress struct {
	log *logging.Logger
	// name is the backup directory; label names what c.Out counts.
	name, label string
	c           fsx.StreamCounters
}

// load returns the count of p, 0 for nil.
func load(p *atomic.Int64) int64 {
	if p == nil {
		return 0
	}
	return p.Load()
}

// logLine logs the counts at debug level; final marks the line at the end.
func (s streamProgress) logLine(final bool) {
	in, out, calls := load(s.c.In), load(s.c.Out), load(s.c.Calls)
	avgWriteKB := 0.0
	if calls > 0 {
		avgWriteKB = float64(out) / float64(calls) / 1024
	}
	suffix := ""
	if final {
		suffix = " final"
	}
	s.log.Debug("I/O progress [%s]%s: input=%.2f MB, %s=%.2f MB, writes=%d, avg write=%.2f KB", s.name, suffix, float64(in)/(1024*1024), s.label, float64(out)/(1024*1024), calls, avgWriteKB)
}

// untilDone logs the progress periodically, and warns once when it stalls,
// until done is closed.
func (s streamProgress) untilDone(done <-chan struct{}) {
	if s.log == nil {
		<-done
		return
	}

	ticker := time.NewTicker(progressLogInterval)
	defer ticker.Stop()

	lastIn := int64(-1)
	lastOut := int64(-1)
	lastCalls := int64(-1)
	var stalledSince time.Time
	stallWarned := false

	for {
		select {
		case <-done:
			s.logLine(true)
			return
		case <-ticker.C:
			currentIn, currentOut, currentCalls := load(s.c.In), load(s.c.Out), load(s.c.Calls)

			changed := currentIn != lastIn || currentOut != lastOut || currentCalls != lastCalls
			if changed {
				s.logLine(false)
				lastIn = currentIn
				lastOut = currentOut
				lastCalls = currentCalls
				stalledSince = time.Time{}
				stallWarned = false
				continue
			}

			if stalledSince.IsZero() {
				stalledSince = time.Now()
				continue
			}
			if !stallWarned && time.Since(stalledSince) >= stallWarnAfter {
				s.log.Warn("[%s] No data was read or written for %.0f s. Check the drives and the network connection. (input=%.2f MB, %s=%.2f MB, writes=%d)", s.name, time.Since(stalledSince).Seconds(), float64(currentIn)/(1024*1024), s.label, float64(currentOut)/(1024*1024), currentCalls)
				stallWarned = true
			}
		}
	}
}

// progressReportInterval is how often TrackProgress reports to the user.
const progressReportInterval = 250 * time.Millisecond

// TrackProgress reports p to rep with Done read from done every
// progressReportInterval, until the returned stop function is called; stop
// reports the final value. A nil rep reports nothing.
func TrackProgress(rep interact.ProgressReporter, p interact.Progress, done *atomic.Int64) (stop func()) {
	if rep == nil {
		return func() {}
	}
	report := func() {
		p.Done = done.Load()
		rep.Progress(p)
	}
	report()
	quit := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(progressReportInterval)
		defer ticker.Stop()
		for {
			select {
			case <-quit:
				return
			case <-ticker.C:
				report()
			}
		}
	}()
	return func() {
		close(quit)
		<-stopped
		report()
	}
}

// Stamp returns a reporter that sets phase and the position of the item
// (index of count, from 1) on every report before passing it to rep. With
// sizes, the size of each of the count items, it also sets the progress of
// the whole phase: the items before, and this one's Done up to its size. An
// estimated size grows with Done, and is Done once the item is finished.
// A nil rep stays nil.
func Stamp(rep interact.ProgressReporter, phase interact.Phase, index, count int, sizes []int64) interact.ProgressReporter {
	if rep == nil {
		return nil
	}
	s := stamped{rep: rep, phase: phase, index: index, count: count}
	if len(sizes) == count && index >= 1 && index <= count {
		for i, n := range sizes {
			if i < index-1 {
				s.before += n
			}
			s.all += n
		}
		s.size, s.sized = sizes[index-1], true
	}
	return s
}

type stamped struct {
	rep          interact.ProgressReporter
	phase        interact.Phase
	index, count int
	// before is the size of the items before this one, size its own, all
	// the phase's; sized is false without sizes.
	before, size, all int64
	sized             bool
}

func (s stamped) Progress(p interact.Progress) {
	p.Phase, p.Index, p.Count = s.phase, s.index, s.count
	size, all := s.size, s.all
	if p.Estimated {
		p.Total = max(p.Total, p.Done)
		if s.sized {
			size = max(size, p.Done)
			if p.Written > 0 {
				size = p.Done
			}
			all += size - s.size
		}
	}
	if all > 0 {
		p.StepDone, p.StepTotal = s.before+min(max(p.Done, 0), size), all
	}
	s.rep.Progress(p)
}

// ReportPhase reports the start of a phase without items or byte counts,
// e.g. unlocking the keys. A nil rep reports nothing.
func ReportPhase(rep interact.ProgressReporter, phase interact.Phase) {
	if rep != nil {
		rep.Progress(interact.Progress{Phase: phase})
	}
}
