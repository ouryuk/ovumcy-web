package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/ovumcy/ovumcy-web/internal/models"
	"github.com/ovumcy/ovumcy-web/internal/services"
	"pgregory.net/rapid"
)

// cycleComparisonFields is the closed field set of the comparison payload, and
// cycleComparisonEntryFields the closed set of each of its cycles. Both are
// present in every response, empty history or not.
var cycleComparisonFields = []string{"cycles", "median_length_days", "median_ovulation_day", "median_period_length_days", "limit"}

var cycleComparisonEntryFields = []string{
	"start_date", "end_date", "length_days", "ovulation_day", "ovulation_confirmed", "ovulation_estimated",
	"period_length_days", "symptom_counts", "length_deviates", "ovulation_day_deviates", "period_length_deviates",
}

// cycleComparisonLimitGen draws the `limit` query as a client may send it:
// absent, unparseable, zero or negative, in range, or above the maximum.
func cycleComparisonLimitGen() *rapid.Generator[string] {
	return rapid.Custom(func(rt *rapid.T) string {
		switch rapid.IntRange(0, 4).Draw(rt, "shape") {
		case 0:
			return ""
		case 1:
			return "abc"
		case 2:
			return strconv.Itoa(rapid.IntRange(-20, 0).Draw(rt, "nonPositive"))
		case 3:
			return strconv.Itoa(rapid.IntRange(1, services.CycleComparisonMaxLimit).Draw(rt, "inRange"))
		default:
			return strconv.Itoa(rapid.IntRange(services.CycleComparisonMaxLimit+1, services.CycleComparisonMaxLimit+40).Draw(rt, "aboveMax"))
		}
	})
}

func normalizedCycleComparisonLimit(raw string) int {
	limit, err := strconv.Atoi(raw)
	if err != nil || limit <= 0 {
		return services.CycleComparisonDefaultLimit
	}
	if limit > services.CycleComparisonMaxLimit {
		return services.CycleComparisonMaxLimit
	}
	return limit
}

// getStatsJSON drives one authenticated stats read, decodes the body into
// `into` and, when the body is an object, also returns it as a field map
// (nil otherwise). The endpoint never fails on the `limit` parameter, so anything
// but 200 is a failure of the property, not an outcome to branch on.
func getStatsJSON(rt *rapid.T, app *fiber.App, authCookie string, path string, into any) map[string]json.RawMessage {
	rt.Helper()

	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Accept-Language", "en")
	request.Header.Set("Cookie", joinCookieHeader(authCookie, timezoneCookieName+"=UTC"))
	request.Header.Set(timezoneHeaderName, "UTC")

	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		rt.Fatalf("GET %s: %v", path, err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		rt.Fatalf("read %s: %v", path, err)
	}
	if response.StatusCode != http.StatusOK {
		rt.Fatalf("GET %s: status %d, want 200\n%s", path, response.StatusCode, body)
	}
	if err := json.Unmarshal(body, into); err != nil {
		rt.Fatalf("decode %s: %v\n%s", path, err, body)
	}
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil
	}
	return raw
}

func assertExactFieldSet(rt *rapid.T, raw map[string]json.RawMessage, fields []string, what string) {
	rt.Helper()
	for _, field := range fields {
		if _, ok := raw[field]; !ok {
			rt.Fatalf("field %q is missing from %s; the field set must not drift with the history", field, what)
		}
	}
	if len(raw) != len(fields) {
		rt.Fatalf("%s carries %d fields, want exactly %v", what, len(raw), fields)
	}
}

func decodeInt(rt *rapid.T, field string, raw json.RawMessage) int {
	rt.Helper()
	var n int
	if err := json.Unmarshal(raw, &n); err != nil {
		rt.Fatalf("%s = %s is not a number: %v", field, raw, err)
	}
	return n
}

func decodeBool(rt *rapid.T, field string, raw json.RawMessage) bool {
	rt.Helper()
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		rt.Fatalf("%s = %s is not a boolean: %v", field, raw, err)
	}
	return b
}

func comparisonTestMedian(values []int) int {
	sorted := append([]int(nil), values...)
	sort.Ints(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid] + 1) / 2
}

// TestCycleComparisonProperty: whatever completed cycles an owner records and
// whatever `limit` a client sends, the comparison describes exactly the last
// cycles of /api/v1/stats/cycles (oldest first, same dates and lengths), the
// limit is the normalised window, arrays are never null, medians are null
// exactly when there is nothing to take a median of, and the field set never
// changes.
func TestCycleComparisonProperty(t *testing.T) {
	app, database, _ := newOnboardingTestAppWithLocation(t, time.UTC)
	user, authCookie, today := newStatsOverviewOwner(t, app, database, "cycle-comparison@example.com")
	symptom := models.SymptomType{UserID: user.ID, Name: "cramps", Icon: "cramps", Color: "#123456"}
	if err := database.Create(&symptom).Error; err != nil {
		t.Fatalf("seed symptom: %v", err)
	}
	// unknownSymptomID is tagged on some logged days and is in no catalogue.
	const unknownSymptomID = 999

	rapid.Check(t, func(rt *rapid.T) {
		if err := database.Where("user_id = ?", user.ID).Delete(&models.DailyLog{}).Error; err != nil {
			rt.Fatalf("clear owner logs: %v", err)
		}
		// Every logged symptom day, keyed by its civil date. A cycle's tags
		// may spill past the next start into a later cycle; the comparison
		// counts a day for whichever cycle contains it.
		taggedDays := map[string]struct{}{}
		// Distinct, descending days-back: explicit cycle starts from the
		// oldest to the one that opens the running cycle.
		starts := rapid.SliceOfDistinct(rapid.IntRange(1, 900), rapid.ID[int]).Draw(rt, "starts")
		sort.Sort(sort.Reverse(sort.IntSlice(starts)))
		// A day carries one log row (user+date is unique): the start days
		// are taken, and a symptom day skips any date already used.
		usedDays := map[string]struct{}{}
		for _, daysBack := range starts {
			usedDays[services.AddCalendarDays(today, -daysBack, time.UTC).Format(statsOverviewDateLayout)] = struct{}{}
		}
		for _, daysBack := range starts {
			if err := database.Create(&models.DailyLog{
				UserID:     user.ID,
				Date:       services.AddCalendarDays(today, -daysBack, time.UTC),
				IsPeriod:   true,
				Flow:       models.FlowMedium,
				CycleStart: true,
			}).Error; err != nil {
				rt.Fatalf("seed cycle start: %v", err)
			}
			offsets := rapid.SliceOfDistinct(rapid.IntRange(1, 60), rapid.ID[int]).Draw(rt, "taggedDays")
			sort.Ints(offsets)
			for _, offset := range offsets {
				if offset >= daysBack {
					continue
				}
				ids := []uint{symptom.ID}
				if rapid.Bool().Draw(rt, "unknownTag") {
					ids = append(ids, unknownSymptomID)
				}
				day := services.AddCalendarDays(today, -(daysBack - offset), time.UTC)
				if _, taken := usedDays[day.Format(statsOverviewDateLayout)]; taken {
					continue
				}
				usedDays[day.Format(statsOverviewDateLayout)] = struct{}{}
				if err := database.Create(&models.DailyLog{
					UserID:     user.ID,
					Date:       day,
					SymptomIDs: ids,
				}).Error; err != nil {
					rt.Fatalf("seed symptom day: %v", err)
				}
				taggedDays[day.Format(statsOverviewDateLayout)] = struct{}{}
			}
		}
		limit := cycleComparisonLimitGen().Draw(rt, "limit")

		history := []CycleHistoryEntryResponse{}
		getStatsJSON(rt, app, authCookie, "/api/v1/stats/cycles", &history)
		payload := CycleComparisonResponse{}
		raw := getStatsJSON(rt, app, authCookie, "/api/v1/stats/cycles/compare?"+url.Values{"limit": {limit}}.Encode(), &payload)
		assertExactFieldSet(rt, raw, cycleComparisonFields, "the comparison payload")

		wantLimit := normalizedCycleComparisonLimit(limit)
		if gotLimit := decodeInt(rt, "limit", raw["limit"]); gotLimit != wantLimit {
			rt.Fatalf("limit %q: reported limit = %d, want %d", limit, gotLimit, wantLimit)
		}

		if string(raw["cycles"]) == "null" || payload.Cycles == nil {
			rt.Fatal("cycles is null; it must be []")
		}
		var cycles []map[string]json.RawMessage
		if err := json.Unmarshal(raw["cycles"], &cycles); err != nil {
			rt.Fatalf("decode cycles: %v", err)
		}
		wantCount := len(history)
		if wantLimit < wantCount {
			wantCount = wantLimit
		}
		if len(starts) < wantCount {
			rt.Fatalf("history lists %d cycles for %d starts; the fixture did not build the state it claims", len(history), len(starts))
		}
		first := len(history) - wantCount
		for index, cycle := range cycles {
			assertExactFieldSet(rt, cycle, cycleComparisonEntryFields, "a compared cycle")
			entry := history[first+index]
			if string(cycle["start_date"]) != strconv.Quote(entry.StartDate) || string(cycle["end_date"]) != strconv.Quote(entry.EndDate) {
				rt.Fatalf("cycle %d spans %s..%s, want the history's %s..%s", index, cycle["start_date"], cycle["end_date"], entry.StartDate, entry.EndDate)
			}
			length := decodeInt(rt, "length_days", cycle["length_days"])
			if length != entry.Length {
				rt.Fatalf("cycle %d length_days = %d, want the history's %d", index, length, entry.Length)
			}
			if periodLength := decodeInt(rt, "period_length_days", cycle["period_length_days"]); periodLength < 1 || periodLength > length {
				rt.Fatalf("cycle %d period_length_days = %d, want within 1..%d", index, periodLength, length)
			}
			if confirmed := decodeBool(rt, "ovulation_confirmed", cycle["ovulation_confirmed"]); confirmed != entry.OvulationConfirmed {
				rt.Fatalf("cycle %d ovulation_confirmed = %v, want the history's %v", index, confirmed, entry.OvulationConfirmed)
			}
			if estimated := decodeBool(rt, "ovulation_estimated", cycle["ovulation_estimated"]); estimated != entry.OvulationEstimated {
				rt.Fatalf("cycle %d ovulation_estimated = %v, want the history's %v", index, estimated, entry.OvulationEstimated)
			}
			// The cycle day of the history's own ovulation date, and null
			// exactly when the history has none.
			if string(cycle["ovulation_day"]) == "null" {
				if entry.OvulationDate != nil {
					rt.Fatalf("cycle %d ovulation_day is null, the history places ovulation on %s", index, *entry.OvulationDate)
				}
			} else {
				if entry.OvulationDate == nil {
					rt.Fatalf("cycle %d ovulation_day = %s, the history places no ovulation", index, cycle["ovulation_day"])
				}
				start, _ := time.Parse(statsOverviewDateLayout, entry.StartDate)
				ovulation, _ := time.Parse(statsOverviewDateLayout, *entry.OvulationDate)
				if day := decodeInt(rt, "ovulation_day", cycle["ovulation_day"]); day != services.CalendarDaysBetween(start, ovulation)+1 {
					rt.Fatalf("cycle %d ovulation_day = %d, want %d", index, day, services.CalendarDaysBetween(start, ovulation)+1)
				}
			}
			var counts []CycleSymptomCountResponse
			if err := json.Unmarshal(cycle["symptom_counts"], &counts); err != nil || counts == nil {
				rt.Fatalf("cycle %d symptom_counts = %s; it must decode to a non-nil slice", index, cycle["symptom_counts"])
			}
			// The symptom is counted once per logged day of the cycle carrying
			// it, and left out when the cycle has none.
			wantDays := 0
			for day := range taggedDays {
				if day >= entry.StartDate && day <= entry.EndDate {
					wantDays++
				}
			}
			if wantDays == 0 {
				if len(counts) != 0 {
					rt.Fatalf("cycle %d counts symptoms on an untagged cycle: %+v", index, counts)
				}
			} else if len(counts) != 1 || counts[0].SymptomID != symptom.ID || counts[0].Name != symptom.Name || counts[0].Days != wantDays {
				rt.Fatalf("cycle %d symptom_counts = %+v, want %s on %d days", index, counts, symptom.Name, wantDays)
			}
		}

		// Medians are null exactly when no cycle was compared; otherwise they
		// are the median of the compared cycles' values.
		for field, value := range map[string]string{
			"median_length_days":        "length_days",
			"median_period_length_days": "period_length_days",
		} {
			if wantCount == 0 {
				if string(raw[field]) != "null" {
					rt.Fatalf("%s = %s, want null for an empty comparison", field, raw[field])
				}
				continue
			}
			values := make([]int, 0, wantCount)
			for _, cycle := range cycles {
				values = append(values, decodeInt(rt, value, cycle[value]))
			}
			if median := decodeInt(rt, field, raw[field]); median != comparisonTestMedian(values) {
				rt.Fatalf("%s = %d, want the median of %v", field, median, values)
			}
		}
	})
}
