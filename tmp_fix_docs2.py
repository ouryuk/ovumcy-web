with open('docs/cycle-prediction.md', 'r') as f:
    content = f.read()

# The file seems to have lost backticks around InferUserLutealPhase and LutealPhase
# Fix them with more flexible matching
import re

# Fix InferUserLutealPhase
content = re.sub(
    r'\(the existing\s+path\)',
    '(the existing `InferUserLutealPhase` path)',
    content
)

# Fix LutealPhase column
content = re.sub(
    r'\(the\s+column\)',
    '(the `LutealPhase` column)',
    content
)

with open('docs/cycle-prediction.md', 'w') as f:
    f.write(content)
print('Done')
