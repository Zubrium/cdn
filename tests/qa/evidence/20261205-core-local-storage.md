# Core local storage — QA evidence, 2026-12-05

## Идентичность прогона

- Run ID: `core-local-storage-20261205-r01`.
- Checkout: `/Users/docup/Projects/website engine`, branch `readiness-20261123`, исходный `HEAD` `b5da10697a4c475e8fe5c50bd87a2f4537055b89` плюс сохранённые незакоммиченные изменения текущего задания.
- Go: `go1.26.4`; каждый тест запускался с `-count=1` и overlay из текущего checkout (`python3 tests/go-overlay.py`). Переменные `TEST_*` передавались только двум явно изолированным PostgreSQL тестам.
- Контракт: [SPEC-local-storage-target.md](../../spec/core/SPEC-local-storage-target.md). Сценарный знаменатель: [LOCAL-STORE-001..011](../../ACCEPTANCE-MATRIX.md).

## Ресурсы и границы изоляции

| Ресурс | Значение и результат |
| --- | --- |
| Docker context | Уже существующий `orbstack`; новый context или VM не создавались. |
| PostgreSQL image | Уже существующий `postgres:17-bookworm`, ID `sha256:1eff563f6c868b9b433566e9f3cf6e5c79fbd3b95bf70ec7277d376cdbfc50d7`; оставлен на месте. |
| Контейнер | `website-engine-core-localstorage-20261205-r01`, run label `core-local-storage-20261205-r01`, ID `42e57b6460f51de52da6fc83219d6915a6852b37afaa8d6b118fab60ff561097`. PostgreSQL data размещались только в tmpfs `/var/lib/postgresql/data` (`rw,noexec,nosuid,nodev,size=512m`); Docker mounts/volumes: 0. |
| Сеть | `website-engine-core-localstorage-net-20261205-r01`, run label `core-local-storage-20261205-r01`, ID `cf45e9818409245c477a5d0d988c0ec73d4e2480b1107a30bedb5ecc7968b1ba`; единственный участник — этот контейнер. |
| Порт | `127.0.0.1:55449 → container:5432`; после cleanup соединение отклонялось (`connect_ex=61`). |
| Базы | `zubrium_core_qa_local_storage_20261205r01_pgfs` и `zubrium_core_qa_local_storage_20261205r01_pgs3`; обе создавались только для этого прогона, перед миграцией проверялись как пустые и без чужих сессий. |
| Credentials | Отдельные роли `core_qa_admin`, `core_qa_migrator`, `core_qa_runtime`; секреты находились только в файле режима `0600` под run directory и не попадали в evidence. |
| S3 | В обоих `*_S3` acceptance использовался in-process protocol mock. Внешние buckets и credentials не создавались. |
| Временные файлы | `/tmp/website-engine-core-local-storage-20261205-r01` (физический путь `/private/tmp/website-engine-core-local-storage-20261205-r01`): credentials, pinned Atlas v1.3.0, overlay, test logs и временная schema inventory. Всё удалено. SQLite acceptance базы тестов создавались в `t.TempDir()` и удалялись тестовым процессом. |

Перед запуском был проверен свободный диск (4.7 GiB); интеграционные PostgreSQL данные были изолированы в tmpfs. Обнаруженные до прогона контейнеры `oncampus-local-*` и их volumes не останавливались и не изменялись. После cleanup все семь ранее работающих `oncampus-local-*` контейнеров оставались запущены. Другие базы, buckets, volumes и пользовательские данные не использовались.

## Результаты независимых сценариев

| Сценарий | Команда/вход и ожидаемый результат | Фактический результат |
| --- | --- | --- |
| LOCAL-STORE-001 | `go -C main test -v -count=1 -overlay=<run>/overlay.json ./internal/config -run '^(TestLoadAndResolveSQLiteFilesystemStorageProfile\|TestLoadAndResolveAllIndependentStorageCombinations\|TestLoadRejectsContradictoryBackendFields)$'`; явные сочетания backend и противоречивые настройки. | PASS: все 4 storage combinations разрешились; противоречивые/неполные конфигурации отклонены. |
| LOCAL-STORE-002 | Свежие SQLite+FS файлы; file/idempotency/revision, FileSet, range, staging, session, второй Runtime и restart. | PASS: `TestSQLiteFilesystemRuntimeAcceptanceSurvivesRestart`; все данные и права чтения пережили restart, второй владелец локальных путей отклонён. |
| LOCAL-STORE-003 | SQLite+S3 с in-process mock; file/session, второй Runtime и restart. | PASS: `TestSQLiteS3RuntimeAcceptanceSurvivesRestart`. |
| LOCAL-STORE-004 | Пустая выделенная PostgreSQL DB + FS; отдельные runtime/migration users, локальный process lock и restart. | PASS: `TestPostgresFilesystemRuntimeAcceptanceSurvivesRestart`; реальная свежая PostgreSQL миграция и FS recovery. |
| LOCAL-STORE-005 | Отдельная пустая PostgreSQL DB + S3 mock; Core v2 file/group/set, staging, cache invalidation listener reconnect. | PASS: `TestDisposableCoreV2FileGroupSetAndCacheAcceptance`; named `--- PASS` marker проверен. |
| LOCAL-STORE-006 | Создание/повторное открытие SQLite схемы; пустая, unmanaged, повреждённая и неизвестная migration history. | PASS: все тесты `core/infrastructure/sqlite`, включая physical schema drift и unsupported version/checksum. |
| LOCAL-STORE-007 | SQL dialect, IDs, JSON, timestamps, arrays, substring search, identity/session и engine-data repositories. | PASS: SQLite infrastructure suite; live inventory из PostgreSQL после migrations и SQLite migration сравнили: **18/18 логических таблиц и имён колонок совпали**. SQLite migration ledger и sequence остаются backend-specific. |
| LOCAL-STORE-008 | SQLite Coordinator: idempotency, конкурентные claimers, complete, reopen/recovery, durable result/prune; запуск worker через Core presentation. | PASS: `TestSQLiteCoordinatorLeaseClaimCompleteRecoveryAcceptance` и `TestSQLiteFilesystemRuntimeCoordinatorAcceptance`. |
| LOCAL-STORE-009 | FS create/read/range/delete, short/long body, collision, symlink, traversal, cancellation и interrupted-upload cleanup. | PASS: `core/infrastructure/objectstore` FS suite; также `core/infrastructure/localstorage` lock tests. |
| LOCAL-STORE-010 | CLI offline backup/restore закрытой SQLite DB; активная FS lock, private atomic image, integrity validation и отказ overwrite. | PASS: CLI `TestSQLiteOfflineBackupAndRestoreCommands`, argument validation и Core SQLite offline tests. |
| LOCAL-STORE-011 | SQLite/FS process locks, rollback/deadline, invalidation overflow и config rejection. | PASS: все соответствующие SQLite pool, localstorage lock, Runtime и config tests. |

Фокусные `-v` результаты дали 22 прохода в SQLite infrastructure, 15 в localstorage/objectstore, 3 SQLite Runtime, 3 config tests и 2 CLI tests; дополнительно по одному live PostgreSQL test для FS и S3. Число тестовых функций не заменяет знаменатель: итог matrix — **11/11 независимых сценарных групп**, в первой группе отдельно проверены **4/4** конфигурации.

Первый запуск PostgreSQL wrapper был исключён из результата: он не экспортировал DSN дочернему процессу и мог завершиться пропуском. После исправления передачи переменных каждый live test повторён на свежей пустой DB с `-v`; сценарии засчитаны только при наличии именованного `--- PASS` marker.

## Финальные проверки текущего checkout

После правок спецификации, TODO, matrix и QA report выполнено отдельно из каждого каталога:

```text
go -C <module> test -count=1 -overlay=<run>/overlay.json ./...
go -C <module> vet ./...
go -C <module> build ./...
```

Модули: `core`, `engines/{website,content,forms,loader,router}`, `workers/{archive,media,prerender}`, `presentation/router`, `presentation/admin/{sites,files,ui,content,forms,router,base}`, `presentation/admin/base/notification`, `presentation/httpauth`, `pkg`, `main`. Результат: **21 × 3 = 63/63 PASS**. В `main/` также прошли `go test -tags=full -count=1 -overlay=<run>/overlay.json ./...`, `go vet -tags=full ./...` и `go build -tags=full ./cmd/zubrium` — ещё **3/3 PASS**. `env GOWORK=off GO111MODULE=off go test ./tests/linter` прошёл.

Во время полного build создался бинарник `main/zubrium`; после проверки его происхождения он удалён. Полный Admin/browser/Compose release sweep после Core persistence изменений не выполнялся: для всей Website Engine этот evidence не подтверждает 100% readiness.

## Cleanup evidence

До удаления повторно подтверждены run labels/IDs, единственный участник сети, отсутствие persistent mounts/volumes, нулевые активные сессии обеих тестовых DB и отсутствие внешних S3 buckets. Удалены только контейнер `website-engine-core-localstorage-20261205-r01`, сеть `website-engine-core-localstorage-net-20261205-r01` и временный каталог текущего run. После удаления `docker ps`, `docker network ls` и `docker volume ls` по run label вернули 0 ресурсов; временный каталог отсутствовал; host port `127.0.0.1:55449` не принимал соединения. Общий PostgreSQL image и существующий Docker context оставлены.
