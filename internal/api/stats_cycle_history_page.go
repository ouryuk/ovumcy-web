package api

// The stats page prints the owner's completed cycles from the SAME result the
// shipped endpoint publishes. The endpoint is the definition; the page is one
// more rendering of it, which is why this file reads the DTO rather than the
// service entries: a field the endpoint publishes cannot go missing from the
// page, and a field the page prints cannot be one the endpoint withholds.

// statsCycleHistoryOvulationState names the three states a completed cycle's
// ovulation day can be in, in the vocabulary the shipped DTO publishes: a day
// confirmed by the owner's own temperature shift, a day estimated from the
// cycle's length and the owner's luteal phase, or no day at all (the date is
// null and both flags are false).
const (
	statsCycleHistoryOvulationConfirmed = "confirmed"
	statsCycleHistoryOvulationEstimated = "estimated"
	statsCycleHistoryOvulationNone      = "none"
)

// The catalogue key each state renders. They sit beside the state they belong
// to, so a state and its wording cannot drift apart, and they are the keys the
// locale reachability barrier reads: the page resolves them at render time, so
// the shipped Go has to name them.
const (
	statsCycleHistoryOvulationConfirmedKey = "stats.cycle_history_ovulation_confirmed"
	statsCycleHistoryOvulationEstimatedKey = "stats.cycle_history_ovulation_estimated"
	statsCycleHistoryOvulationNoneKey      = "stats.cycle_history_ovulation_unknown"
)

// statsCycleHistoryRow is one completed cycle as the stats page prints it.
//
// Every field is a field GET /api/v1/stats/cycles publishes, and the dates are
// the same strings the endpoint publishes — a calendar day, never an instant.
// The row carries the DTO's flag as a machine-readable state beside the
// catalogue key its wording comes from, so a spec can address the copy by key
// instead of re-typing a sentence the catalogue owns.
type statsCycleHistoryRow struct {
	StartDate         string
	EndDate           string
	Length            int
	OvulationDate      string
	OvulationState     string
	OvulationLabelKey string
}

// statsCycleHistoryRows maps the shipped cycle-history DTO onto the rows the
// stats page prints.
//
// The DTO is the input on purpose: the page and the endpoint then publish the
// same per-cycle definition, down to the date spelling and the two mutually
// exclusive flags, and neither surface can disagree about which cycles exist.
//
// An empty history is an empty list, never a nil slice: the page asks whether
// there are rows, and a nil slice would answer that question the same way an
// empty one does — but a range over it and a count of it read better when the
// list is a list.
func statsCycleHistoryRows(response []CycleHistoryEntryResponse) []statsCycleHistoryRow {
	rows := make([]statsCycleHistoryRow, 0, len(response))
	for _, entry := range response {
		row := statsCycleHistoryRow{
			StartDate: entry.StartDate,
			EndDate:   entry.EndDate,
			Length:    entry.Length,
		}
		switch {
		case entry.OvulationConfirmed:
			row.OvulationState = statsCycleHistoryOvulationConfirmed
			row.OvulationLabelKey = statsCycleHistoryOvulationConfirmedKey
		case entry.OvulationEstimated:
			row.OvulationState = statsCycleHistoryOvulationEstimated
			row.OvulationLabelKey = statsCycleHistoryOvulationEstimatedKey
		default:
			row.OvulationState = statsCycleHistoryOvulationNone
			row.OvulationLabelKey = statsCycleHistoryOvulationNoneKey
		}
		if entry.OvulationDate != nil {
			row.OvulationDate = *entry.OvulationDate
		}
		rows = append(rows, row)
	}
	return rows
}
