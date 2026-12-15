### Changed

- **Predictions now use your measured luteal phase.** When at least three completed cycles carry
  temperature-confirmed ovulations, the projection uses their median luteal length (the number `/stats`
  already reports) ahead of the signal-based inference and the 14-day default, and the dashboard says the
  ovulation estimate comes from your own cycle history. The stats overview API and `ovumcy predict` also
  report `luteal_phase_source` and `luteal_phase_measured_cycles`.
