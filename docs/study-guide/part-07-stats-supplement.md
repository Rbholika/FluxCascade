### Also used

- **Chi-square goodness-of-fit (uniformity guard):** after the CRN draws were found to
  cluster (E35), a chi-square test over binned draws guards that the FNV-1a + splitmix64
  stream is uniform before any analysis trusts it. Used in the chaos/CRN path
  (`gateway-go/internal/chaos/`).
- **ABBA ordering (design, not a test):** in D29 the two arms run back-to-back per task in
  ABBA order, so provider time-drift is shared evenly across arms — the same variance-
  reduction idea as CRN, applied to the run schedule rather than the random draws.
