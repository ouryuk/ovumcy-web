with open('docs/cycle-prediction.md', 'r') as f:
    content = f.read()

# Update the "How cycle length and luteal phase are chosen" section
old = '''## How cycle length and luteal phase are chosen

- **Cycle length** is the median of the owner's recent observed cycles (a cycle
  being the gap between two detected period starts). The median is used rather
  than the mean, so a single missed-log gap that merges two cycles cannot skew
  the estimate. When there is not enough history, the owner's configured value
  is used — for the next-period estimate only; see "First cycle" below.
- **Luteal phase** defaults to the fixed 14-day model value, but is refined for
  the owner when their logs carry enough signal: when basal body temperature or
  cervical-mucus entries place the ovulation inside past cycles, each of those
  observations becomes a luteal length by Step 2a and the average of them
  replaces the default. A cycle whose inferred luteal length falls outside a
  10–20 day window is **discarded** from that average rather than pulled to the
  nearest edge of it, and the refinement needs at least two surviving cycles, so
  a single odd reading cannot move the estimate on its own. That window is an
  engineering outlier filter over *inferred* lengths, not a clinical boundary:
  luteal phases at or below its floor occur and are ordinary — a TTC cohort
  anchored on ovulation tests put 18 % of cycles at 11 days or fewer counting
  the ovulation day itself, which is 10 or fewer on the count this document
  uses, which excludes it — so a discarded sample is one this inference declines
  to average, never a measurement shown to be wrong and never a statement about
  the owner's body. The cervical-mucus signal estimates ovulation as the day
  after the last egg-white (peak-quality) mucus day of the cycle; self-observed
  peak days can differ from reference ovulation by a day or more, which is
  another reason the inferred luteal length stays an estimate. With little or no
  such data, or with fewer than two surviving samples, the fixed 14-day default
  stands — it is the model's constant, not a value observed from this owner, and
  no surface may present it as evidence of a personalised luteal phase.
  Individual luteal phases vary (commonly 11–17 days), which is one reason
  predictions remain estimates.
- For irregular cycles the app widens the prediction into a range rather than a
  single date. The range and variability statistics (shortest/longest cycle and
  the sample standard deviation) are computed over the same recent-cycle window
  as the median, so an old outlier cycle stops affecting them once it ages out'''

new = '''## How cycle length and luteal phase are chosen

- **Cycle length** is the median of the owner's recent observed cycles (a cycle
  being the gap between two detected period starts). The median is used rather
  than the mean, so a single missed-log gap that merges two cycles cannot skew
  the estimate. When there is not enough history, the owner's configured value
  is used — for the next-period estimate only; see "First cycle" below.
- **Luteal phase** is resolved in a three-tier precedence (see Step 1 above):
  1. **MEASURED — the owner's own completed cycles**  
     The **median** luteal length across the owner's completed cycles whose
     ovulations were **confirmed by basal body temperature** (the same cycles the
     stats page's luteal-length statement reports, for at least three measured
     cycles). The per-cycle length is measured as the days between the confirmed
     ovulation date and the next period start (the parameter the model consumes,
     not the calendar span that counts the ovulation day). The median is the
     **lower middle** of the sorted lengths: for an even sample it names a length
     a cycle actually ran, not a half-day no cycle did.
  2. **INFERRED — the owner's logged signals**  
     The **average** luteal length over cycles whose ovulations were inferred from
     basal body temperature shifts or cervical-mucus peaks (the existing
     `InferUserLutealPhase` path). A cycle whose inferred luteal length falls
     outside a 10–20 day window is **discarded** from that average rather than
     pulled to the nearest edge of it, and the refinement needs at least two
     surviving cycles, so a single odd reading cannot move the estimate on its
     own. That window is an engineering outlier filter over *inferred* lengths,
     not a clinical boundary: luteal phases at or below its floor occur and are
     ordinary — a TTC cohort anchored on ovulation tests put 18 % of cycles at
     11 days or fewer counting the ovulation day itself, which is 10 or fewer on
     the count this document uses, which excludes it — so a discarded sample is
     one this inference declines to average, never a measurement shown to be
     wrong and never a statement about the owner's body. The cervical-mucus
     signal estimates ovulation as the day after the last egg-white
     (peak-quality) mucus day of the cycle; self-observed peak days can differ
     from reference ovulation by a day or more, which is another reason the
     inferred luteal length stays an estimate.
  3. **DEFAULT — the model constant**  
     The 14-day model constant (`defaultLutealPhaseDays`), or the stored cache of
     an earlier inference (the `LutealPhase` column) when it differs from 14.
     With little or no signal data, or with fewer than two surviving samples for
     the inference, and fewer than three measured cycles for the measurement,
     the fixed 14-day default stands — it is the model's constant, not a value
     observed from this owner, and no surface may present it as evidence of a
     personalised luteal phase. Individual luteal phases vary (commonly 11–17
     days), which is one reason predictions remain estimates.
- For irregular cycles the app widens the prediction into a range rather than a
  single date. The range and variability statistics (shortest/longest cycle and
  the sample standard deviation) are computed over the same recent-cycle window
  as the median, so an old outlier cycle stops affecting them once it ages out'''

content = content.replace(old, new)

with open('docs/cycle-prediction.md', 'w') as f:
    f.write(content)
print('Done')
