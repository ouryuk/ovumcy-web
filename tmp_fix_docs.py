with open('docs/cycle-prediction.md', 'r') as f:
    content = f.read()

# Fix the missing backticks in the three-tier section
content = content.replace(
    '   cycles whose ovulations were inferred from\n   basal body temperature shifts or cervical-mucus peaks (the existing\n    path). Samples below the 10-day floor',
    '   cycles whose ovulations were inferred from\n   basal body temperature shifts or cervical-mucus peaks (the existing\n   `InferUserLutealPhase` path). Samples below the 10-day floor'
)

content = content.replace(
    'The 14-day model constant (), or the stored cache of\n   an earlier inference (the  column) when it differs from 14.',
    'The 14-day model constant (`defaultLutealPhaseDays`), or the stored cache of\n   an earlier inference (the `LutealPhase` column) when it differs from 14.'
)

with open('docs/cycle-prediction.md', 'w') as f:
    f.write(content)
print('Done')
