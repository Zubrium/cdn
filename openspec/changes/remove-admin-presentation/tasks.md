## 1. Gate
- [x] Verify HCL publication and restart on a disposable stack before removal ([53249283258](https://github.com/Zubrium/cdn/actions/runs/53249283258)).

## 2. Implementation
- [x] Remove Admin UI, HTTP presentation and unused dependencies.
- [x] Retain private health and isolated configuration RPC.
- [x] Move public transport and form security settings to Router.
- [x] Update profiles, Compose, CI and documentation.

## 3. Acceptance
- [x] Run module checks and headless publication acceptance after removal.
- [x] Verify public route isolation, form security and restart.
- [ ] Record separate product load results and cleanup evidence.

Module and isolation evidence: [QA gates](../../../tests/qa/evidence/headless-qa-gates-53d4508.md), [headless acceptance](../../../tests/qa/evidence/headless-rc6-297992d.md). Product load remains open.
