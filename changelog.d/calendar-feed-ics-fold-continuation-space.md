### Fixed

- **Calendar (.ics) feed lines stay within the 75-octet limit after folding.** When a long content line (e.g. a
  translated disclaimer) was split, a continuation line could reach 76 octets on the wire because the leading space
  of the folded line was not counted toward the limit. Strict calendar clients may reject such a line. Folding now
  reserves that space, and multi-byte characters are covered by tests so they are never split across a fold.
