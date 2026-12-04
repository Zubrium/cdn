# QA report — Website Engine MVP

Состояние на 4 декабря 2026 года. Checkout: ветка `readiness-20261123`, HEAD `c5abb17`. Release readiness не подтверждена: полный свежий sweep всех обязательных сценариев и проверок на итоговом checkout ещё не выполнен.

## Свежие результаты

| Прогон | Команда/область | Результат | Ограничение |
| --- | --- | --- | --- |
| r178 | `python3 tests/qa/run-test-suite.py ci --with-build`; 21 Go-модуль и Admin | 96/96 static gates; `main` full profile: `go test`, `go vet`, `go build` — 3/3 PASS. | Запуск был на `b1a1535`. Между ним и текущим checkout менялись тесты/QA/docs, не runtime-код; финальный static sweep всё равно требуется. Report: [machine report](../output/readiness-current-261203-mvp-r120/release-codex-r178-static/report-r178.json). |
| r185 | Disposable PostgreSQL/MinIO: Website, Core, Core cache, Coordinator lifecycle | 4/4 gates PASS; 16 exact scenarios PASS из выбранного набора 147: WEB-012/018/019/020/021/022, CORE-001, CACHE-015, CC-007..013, CC-031. | Остальные 131 сценарий не запускались этим выбором. [Preflight](../output/readiness-current-261203-mvp-r120/release-codex-r185-int/preflight-r185.md), [report](../output/readiness-current-261203-mvp-r120/release-codex-r185-int/integration-report.json), [cleanup](../output/readiness-current-261203-mvp-r120/release-codex-r185-int/cleanup-verification-r185.md). |
| r186 | Disposable OTLP Collector/OpenObserve integration | 1/1 gate PASS; OBS-001..010 — 10/10 PASS. | Только Observability ledger. [Preflight](../output/readiness-current-261203-mvp-r120/release-codex-r186-obs/preflight-r186.md), [report](../output/readiness-current-261203-mvp-r120/release-codex-r186-obs/obs-integration-report.json), [cleanup](../output/readiness-current-261203-mvp-r120/release-codex-r186-obs/cleanup-verification-r186.md). |
| r187 | `tests/qa/run-website-router-e2e.sh`, filtered `TestRouterFileDisposition/E2E-ROUTER-006` | E2E-ROUTER-006 PASS на точном `/qa`; также LOADER-005 и WEB-038 PASS. | Целевой browser run, не полный E2E suite. [Preflight](../output/readiness-current-261203-mvp-r120/release-codex-r187-routerexact/preflight-r187.md), [Playwright](../output/e2e/codex-r187-routerexact/playwright.log), [Loader](../output/e2e/codex-r187-routerexact/loader-resume.log), [WEB-038](../output/e2e/codex-r187-routerexact/website-build-recovery-runner.log), [cleanup](../output/readiness-current-261203-mvp-r120/release-codex-r187-routerexact/cleanup-verification-r187.md). |

В r187 создавались только run-scoped PostgreSQL/MinIO tmpfs, два контейнера и одна сеть в `colima-codex-r153-uipol`; все они удалены. Порты 58270–58275 свободны после прогона. Существующий Docker volume сохранён; Vitasil и другие Docker contexts не затрагивались.

## Знаменатели и browser acceptance

14 JSON-ledgers содержат 147 независимых input/result сценариев. r178, r185 и r186 — отдельные, частичные прогоны, а не один полный sweep. Для r185 знаменатель выбранного live-набора — 147, исполнено 16; 131 сценарий остался `not_run`. Исторические результаты не превращаются в PASS текущего прогона.

UI-POL-001..013 — отдельный browser denominator 13. Подтверждено 11 PASS, включая точный `/qa` для UI-POL-009 в r187; UI-POL-004 Lighthouse — `not_run`, UI-POL-013 — `partial` (не проверены disabled profile, initial empty state и доставка события). Полный прежний browser run r176 прошёл 30/30; он не заменяет свежий целевой или полный прогон.

## Оставшиеся release blockers

- Полный финальный sweep: для каждого Go-модуля `go test ./...`, `go vet ./...`, `go build ./...`; для `main` также профиль `full`; Admin typecheck/test/build/ESLint и полный disposable browser/E2E suite.
- Website retirement: authoritative page↔route lifecycle, create-vs-tombstone и Coordinator restart после Router withdrawal до `retired`.
- Workers: отдельные проверяемые scenarios для Archive, Media и Prerender — resource limits, cancellation, retry после restart и точечная cleanup в production profiles.
- Admin browser: Lighthouse UI-POL-004 и недостающие состояния notifications UI-POL-013.
- До подключения к deployment проверить изолированным способом наличие старых durable Media jobs; неизвестные базы и buckets не обследовать и не очищать.

Подробные входы и результаты приведены в [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md), активные задачи — в [TODO](TODO-admin-snapshots-content-files.md). Observability module scope: [TODO/evidence](TODO-observability.md).
