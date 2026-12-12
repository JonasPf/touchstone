---
name: table-to-json
description: Convert TSV files to JSON arrays of objects, one object per row, keyed by the header row. Use when the user asks to convert TSV data to JSON.
---

# Table to JSON

1. Read the CSV or TSV file. The first row holds the field names. A `.csv` file is comma-separated, a `.tsv` file tab-separated.
2. Write a JSON array with one object per data row, keyed by the field names. Keep values as strings.
3. Write the JSON next to the input file, with the same name and a `.json` extension, indented by 2 spaces.
