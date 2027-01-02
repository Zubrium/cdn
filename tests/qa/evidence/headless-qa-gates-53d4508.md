# CDN QA gates at 53d4508

A clean local clone of 53d4508b5f86da234388dc4a7cb224cc678a46b1
was checked on the isolated QA disk. The only installed frontend dependencies
were linked into an ignored node_modules directory. Git reported dirty=false.

Command: python3 tests/qa/run-test-suite.py ci --with-build

| Result | Count |
| --- | ---: |
| Gates passed | 73 / 73 |
| Scenarios passed | 77 / 112 |
| Scenarios not run | 18 |
| Scenarios blocked | 17 |
| Executable coverage | 95 / 95 |
| Scenario readiness | 68.75% |

The command includes Go test/vet/build for each workspace module and public
feature runtime lint, tests and build. Integration and browser scenarios are
separately gated; the executable coverage metric does not prove their success.
Public Router admission scenarios CONC-001, CONC-002 and CONC-011 are now
tested against the Router transport after removal of Admin.
