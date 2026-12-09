with open('docs/cycle-prediction.md', 'r') as f:
    content = f.read()

# Insert the three-tier resolution section after the constants table and before Step 1
old = '''### Step 1 — resolve the luteal phase

```
luteal ≤ 0          → 14   (default)
0 < luteal < 10     → 10   (minimum)
luteal ≥ 10         → luteal
```'''

new = '''### Step 1 — resolve the luteal phase: three-tier precedence

The projection consumes the luteal phase in a fixed order. The first tier that
produces a value wins; the clamps below are applied to whatever that value is.

1. **MEASURED — the owner's own completed cycles**  
   The median luteal length across the owner's completed cycles whose
   ovulations were **confirmed by basal body temperature** (the same cycles the
   stats page's luteal-length statement reports, for at least three measured
   cycles). The per-cycle length is measured as the days between the confirmed
   ovulation date and the next period start (the parameter the model consumes,
   not the calendar span that counts the ovulation day). The median is the
   **lower middle** of the sorted lengths: for an even sample it names a length
   a cycle actually ran, not a half-day no cycle did.

2. **INFERRED — the owner's logged signals**  
   The average luteal length over cycles whose ovulations were inferred from
   basal body temperature shifts or cervical-mucus peaks (the existing
   `InferUserLutealPhase` path). Samples below the 10-day floor or above 20 days
   are discarded before averaging; at least two surviving samples are required.

3. **DEFAULT — the model constant**  
   The 14-day model constant (`defaultLutealPhaseDays`), or the stored cache of
   an earlier inference (the `LutealPhase` column) when it differs from 14.

The clamps are the model's own and are unchanged by the new path:

```
luteal ≤ 0          → 14   (default)
0 < luteal < 10     → 10   (minimum)
luteal ≥ 10         → luteal
```'''

content = content.replace(old, new)

with open('docs/cycle-prediction.md', 'w') as f:
    f.write(content)
print('Done')
