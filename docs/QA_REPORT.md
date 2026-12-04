# QA report — Website Engine MVP

Состояние на 4 декабря 2026 года. Checkout: ветка `readiness-20261123`, HEAD `d62f7659ab4327d0457895b6716ca029c9c1f4ae`. Система не объявляется release-ready: 20 согласованных сценариев ещё не исполнены, часть browser/worker приёмки остаётся открытой.

## Проверки текущего checkout

| Область | Команда и результат | Evidence и ограничения |
| --- | --- | --- |
| Static sweep | `python3 tests/qa/run-test-suite.py ci --with-build`: 97/97 gates PASS, 0 fail/blocked. Включены `go test ./...`, `go vet ./...`, `go build ./...` для 21 Go-модуля; Admin typecheck, test, build и ESLint также прошли. | [Текущий машинный отчёт](../output/test-report.json). Сценарный раздел этого static-only отчёта: 90/147 pass, 54 not_run, 3 blocked. |
| Main full profile | `go test -tags=full ./...`, `go vet -tags=full ./...`, `go build -tags=full ./...`: 3/3 PASS в r188. | [test](../output/readiness-20261204-mvp-r188-static/full-profile/go-test-full.log), [vet](../output/readiness-20261204-mvp-r188-static/full-profile/go-vet-full.log), [build](../output/readiness-20261204-mvp-r188-static/full-profile/go-build-full.log). Выполнено на родительском HEAD `8c19d2f`; текущий коммит меняет только QA runner/tests, повтор full-tagged команд на `d62f765` не выполнялся. |
| Disposable browser/E2E | r189: Playwright 30/30; отдельно LOADER-005, WEB-038 после двух full-profile restart, CACHE-009 через disposable nginx и FORMS-LIVE-010 после restart прошли. Target identity проверен перед browser writes. | [Playwright](../output/e2e/codex-r189-fullqa/playwright.log), [target verification](../output/e2e/codex-r189-fullqa/verify-target.log), [cleanup](../output/readiness-20261204-mvp-r188-static/cleanup-verification-r189.md). UI-POL-013 подтвердил reconnect/no-polling только в пределах проверенного input; вся политика остаётся partial. |
| PostgreSQL/S3 integration | r190: Website, Core, Core cache и Coordinator lifecycle — 4/4 gates; 16 distinct scenarios PASS. | [Preflight](../output/readiness-20261204-mvp-r188-static/integration-preflight-r190.md), [report](../output/readiness-20261204-mvp-r188-static/integration-report-r190.json), [cleanup](../output/readiness-20261204-mvp-r188-static/cleanup-verification-r190.md). Остальные сценарии этой выборки не запускались. |
| Observability | r191 attempt 2: 1/1 gate и OBS-001..010 — 10/10 PASS, включая поиск log/trace/metric и outage/recovery. | [Preflight](../output/readiness-20261204-mvp-r188-static/observability-preflight-r191.md), [report](../output/readiness-20261204-mvp-r188-static/observability-r191/obs-integration-report-r191-attempt2.json), [cleanup](../output/readiness-20261204-mvp-r188-static/observability-r191/cleanup-verification-r191.md). Первая попытка остановилась на требовании сложности пароля OpenObserve; рабочий код не менялся. |

Disposable прогоны использовали только отдельный Docker context `colima-codex-r153-uipol`, run-scoped PostgreSQL/MinIO/OpenObserve tmpfs, отдельные credentials и loopback-порты. Cleanup проверен после каждого запуска; предсуществовавший anonymous volume сохранён. Другие Docker contexts, пользовательские данные и Vitasil stack не затрагивались.

## Знаменатели и фактическая приёмка

В product scenario ledger — 147 независимых input/result scenarios. Static-only отчёт отражает 90 pass. Дедупликация по scenario ID с отдельными свежими результатами r189/r190/r191 даёт **127/147 pass (86,39%)**, 20 not_run, 0 fail и 0 остающихся blocked. Это сверка отдельных отчётов, а не поле текущего `run-test-suite.py`; UI policy и дополнительные browser тесты имеют отдельные знаменатели и не прибавляются к 147.

Оставшиеся product scenarios: CC-006, CC-015..022, CC-024, CC-025, CC-029, CC-030; CONC-008; ROUTER-CAS-001; WEB-031..033 и WEB-040..041. Старые PASS для этих входов не считаются текущим подтверждением, если они относятся к более раннему checkout.

UI-POL-001..013 — отдельный browser denominator 13: 11 полностью подтверждены, UI-POL-013 частичный, UI-POL-004 Lighthouse не запускался. Полный r189 harness 30/30 не закрывает отсутствующие входы disabled notification profile, initial empty fetch и event delivery.

`coverage_percent: 100` в static report означает, что покрыты все 144 исполняемых ledger entries; это не readiness 100%. Текущая release readiness не подтверждена.

## Оставшиеся blockers

- Выбрать authoritative lifecycle page↔route для UI-created routes. Связь сейчас поступает из startup registry; от неё зависят WEB-040/041, create-vs-tombstone и восстановление Coordinator после Router withdrawal.
- Исполнить оставшиеся 20 product scenarios, включая Router CAS и Website retirement lifecycle.
- Завершить UI-POL-004 Lighthouse и недостающие ветви UI-POL-013.
- Зафиксировать отдельные worker input/result scenarios и проверить Archive, Media и Prerender в production profiles: resource limits, cancellation, retry после restart и точечную cleanup.
- До deployment подтвердить начальное состояние durable Media jobs только на выделенном disposable fixture; неизвестные базы/buckets не обследовать и не очищать.

Активный список работ: [TODO](TODO-admin-snapshots-content-files.md). Исполняемые входы и результаты: [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md). Observability: [TODO/evidence](TODO-observability.md).
