none

Test-only: the CSV half of the export/import pair now has direct unit tests, with
no production change and no behaviour change.

The CSV direction is two halves of one vocabulary — the exporter writes
human-readable labels ("Spotting", "Egg white", "Sleep disruption") and the
importer reads them back into the stored enums — and the two halves live in
different files. The existing coverage proved the pair works together for the
values one database-backed round-trip happens to use, and said nothing about the
rest of the vocabulary or about the import side's own rules.

The new file pins the label vocabulary in both directions: every label the
exporter writes is read back as the value it came from, for flow, sex activity,
cervical mucus, pregnancy test and the whole cycle-factor catalog in one cell;
every value the importer accepts out of vocabulary collapses to the documented
neutral one (mood, temperature, cervical mucus, cycle factors, the free-text
list); the exporter's CSV-injection apostrophe is removed exactly where the
exporter put it and nowhere else; and the pure per-field leniency layer that
decides what a restored record becomes is pinned for a record inside the
vocabulary, for one outside it, and for a day that is not a period day.
