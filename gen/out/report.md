# Generator report

Written by `gen/gkgen.py gen`. Counts are functions.

- 7855 functions in 692 rows: 5231 bound, 1922 bridged, 702 skipped, 0 failed, 0 not attempted yet.
- 498 node types (264 elements), 22 builder traits, 123 enums, 62 enums with data, 105 records, 28 Into sets, 68 handler shapes, 3146 style tokens, 244 palette colors, 140 theme colors.
- Names that collided: 4.

## Compiler rounds

| round | judge | errors | items or types refused | errors outside any item |
|---|---|---|---|---|
| 1 | rust | 1 | 1 | 0 |
| 2 | rust | 3 | 3 | 0 |
| 3 | rust | 1 | 1 | 0 |
| 4 | rust | 0 | 0 | 0 |

## Not attempted yet, by reason

| reason | functions |
|---|---|

## Skipped, by reason

| reason | functions |
|---|---|
| value-helper | 234 |
| builder-getter | 199 |
| rust-only-extension | 183 |
| third-party-type | 45 |
| feature-off | 26 |
| deprecated | 11 |
| builder-mutator | 3 |
| test-only | 1 |

## Refused by a compiler (quarantined)

| what | judge | error |
|---|---|---|
