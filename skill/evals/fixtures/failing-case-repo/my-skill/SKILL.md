---
name: csv-to-json
description: Convert CSV files to JSON arrays of objects, one object per row, keyed by the header row. Use when the user asks to convert CSV data to JSON.
---

# CSV to JSON

1. Read the CSV file. The first row holds the field names.
2. Write a JSON array with one object per data row, keyed by the field names. Keep values as strings, even ones that look like numbers, so IDs and ZIP codes keep their leading zeros.
3. Write the JSON next to the CSV, with the same name and a `.json` extension, indented by 2 spaces.
