package services

import (
	"sort"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// The luteal phase the projection consumes has one provenance, and every
// surface that reports it says which. The three spellings are wire values —
// they travel in the JSON API and in the operator CLI — so they are named here
// once and never spelled at a call site.
const (
	// LutealPhaseSourceMeasured: the owner's own completed cycles measured
	// the length. It is the measurement the stats page's luteal-length
	// statement reports, and the prediction consumes the same number.
	LutealPhaseSourceMeasured = "measured"
	// LutealPhaseSourceInferred: the owner's own logged signals inferred the
	// length — basal body temperature or cervical mucus.
	LutealPhaseSourceInferred = "inferred"
	// LutealPhaseSourceDefault: the 14-day model constant. It is the model's
	// constant, never a value observed from this owner.
	LutealPhaseSourceDefault = "default"
)

// EffectiveLutealPhase is the luteal phase the projection consumes, with the
// provenance the surfaces report.
//
// Days is the PARAMETER the model consumes: the number of days that follow
// ovulation. It is not the calendar span from an ovulation date to the next
// period start, which counts the ovulation day itself and runs one day longer
// (see calcLutealPhase and docs/cycle-prediction.md, "Step 2a").
type EffectiveLutealPhase struct {
	Days   int
	Source string
	// MeasuredCycles counts the completed cycles the measurement covers. It is
	// zero unless Source is LutealPhaseSourceMeasured.
	MeasuredCycles int
}

// ownerLutealMeasurement is the owner's own measured luteal phase across their
// completed cycles: the median of the lengths those cycles ran.
type ownerLutealMeasurement struct {
	Days   int
	Cycles int
}

// resolveEffectiveLutealPhase resolves the luteal phase the projection
// consumes for this owner, and where that value came from.
//
// Three sources, in this order:
//
//  1. MEASURED — the owner's own completed cycles measured the length. It is
//     the median of the lengths those cycles ran, which is the measurement
//     the stats page's luteal-length statement reports, over the same rows and
//     with the same arithmetic, for at least minimumPhaseInsightCycles
//     cycles. The prediction therefore consumes the number the owner can
//     already read on the stats page, instead of a second statistic over a
//     different sample set.
//  2. INFERRED — the owner's logged signals inferred the length (basal body
//     temperature or cervical mucus), for at least two cycles that carry one.
//     This is the older path, and it still answers for the accounts the
//     measurement cannot: no confirmed ovulation in three completed cycles.
//  3. DEFAULT — the 14-day model constant, or the stored cache of an earlier
//     inference, which the column's own writers refresh from the owner's logs.
//
// The clamps are the model's own (ResolveLutealPhase): a measured length
// below minLutealPhaseDays is raised to it, and an unset value falls back to
// defaultLutealPhaseDays. Nothing here moves either end.
func resolveEffectiveLutealPhase(user *models.User, logs []models.DailyLog, stats CycleStats, now time.Time, location *time.Location) EffectiveLutealPhase {
	if location == nil {
		location = time.UTC
	}

	// The owner's own measurement, over the same rows the stats page's
	// luteal-length statement reads.
	rows := buildCycleHistoryFromLogs(user, logs, stats, now, location)
	if measurement, ok := measureOwnerLutealPhase(rows); ok {
		return EffectiveLutealPhase{
			Days:           ResolveLutealPhase(measurement.Days),
			Source:         LutealPhaseSourceMeasured,
			MeasuredCycles: measurement.Cycles,
		}
	}

	// The owner's logged signals.
	if inferred, ok := InferUserLutealPhase(logs, location); ok {
		return EffectiveLutealPhase{Days: inferred, Source: LutealPhaseSourceInferred}
	}

	// The stored cache of an earlier inference over the owner's logs, or the
	// model default. The column holds the inference when it could refine one
	// and the constant when it could not, so a resolved value that differs
	// from the constant is the owner's own — and an unset column (zero) is
	// the constant, exactly as ResolveLutealPhase reads it.
	stored := ResolveLutealPhase(user.LutealPhase)
	source := LutealPhaseSourceDefault
	if stored != defaultLutealPhaseDays {
		source = LutealPhaseSourceInferred
	}
	return EffectiveLutealPhase{Days: stored, Source: source}
}

// measureOwnerLutealPhase measures the owner's luteal phase length across
// their completed cycles and resolves it into the parameter the projection
// consumes.
//
// It reads the SAME rows and the SAME measurement the stats page's
// luteal-length statement reports: a completed cycle whose ovulation the
// owner's recorded temperatures CONFIRMED, measured by lutealLengthOfCycle
// from that ovulation day to the next cycle start. A cycle that fell back on
// the length-based estimate is not measured — it would echo the account's own
// luteal setting back to it.
//
// The gate is the statement's own: at least minimumPhaseInsightCycles measured
// cycles. Below that the owner has not measured a phase, and the resolution
// falls back to the signal-based inference or to the model default.
//
// The median is the lower middle of the sorted lengths, the same rule the
// statement uses: an even sample then names a length a cycle actually ran
// rather than a half-day no cycle did. It is also the statistic that survives
// one odd cycle — which is why the measured value may stand in for the model
// constant where the signal-based inference's average could not.
func measureOwnerLutealPhase(rows []CycleHistoryEntry) (ownerLutealMeasurement, bool) {
	lengths := make([]int, 0, len(rows))
	for _, row := range rows {
		if row.Length <= 0 || row.OvulationDate.IsZero() || !row.OvulationConfirmed {
			continue
		}
		lengths = append(lengths, lutealLengthOfCycle(row))
	}
	if len(lengths) < minimumPhaseInsightCycles {
		return ownerLutealMeasurement{}, false
	}

	return ownerLutealMeasurement{Days: lowerMiddleMedian(lengths), Cycles: len(lengths)}, true
}

// lowerMiddleMedian is the lower middle of the sorted values: for an even
// sample it names a value the sample actually carries, not the half-day
// between two.
//
// It is deliberately NOT medianInt (cycles.go), which rounds the midpoint of
// an even sample to a day no cycle ran. The luteal-length statement and the
// prediction's effective luteal phase share this one rule, so the number the
// owner reads and the number the projection consumes cannot drift apart.
func lowerMiddleMedian(values []int) int {
	if len(values) == 0 {
		return 0
	}

	sorted := append([]int(nil), values...)
	sort.Ints(sorted)
	return sorted[(len(sorted)-1)/2]
}
