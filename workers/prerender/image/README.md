# Образ Prerender

Соберите образ воркера под архитектуру Docker-хоста. Базовый образ закреплён по digest, Playwright устанавливается из lock-файла.

```sh
docker build --platform linux/arm64 --tag website-engine-prerender:local workers/prerender/image
docker image inspect website-engine-prerender:local --format '{{.Id}}'
```

Локальный вывод `.Id` имеет вид `sha256:<64 hex>` и задаёт неизменяемый Docker image ID; его можно указать непосредственно в `prerender.sandbox_image`. После публикации в registry используйте canonical `repository@sha256:<digest>` и соответствующий `sandbox_platform`. Mutable tags отклоняются. Хосту нужен cgroup v2 и поддержка непривилегированных user namespaces для Chromium. Директория staging должна существовать с правами `0700` и быть доступна Docker как bind mount.

Воркера запускает Go supervisor. Он передаёт фиксированному runner только каталоги текущей задачи в режиме чтения. У контейнера нет внешней сети, root filesystem доступна для чтения, все capabilities сняты. Chromium запускается от `pwuser` с собственным sandbox. Supervisor проверяет ограничения в самом контейнере при каждом запуске.

Профиль seccomp основан на [Moby profiles a0fa708](https://github.com/moby/profiles/blob/a0fa70805f742f7da15b367770d802ea2a86c68b/seccomp/default.json), Apache-2.0. Добавлены правила для user namespaces по [инструкции Playwright](https://playwright.dev/docs/docker) и для `chroot`, который использует Chromium zygote внутри собственного namespace. Linux по-прежнему проверяет наличие capability в соответствующем namespace.

Для проверки собранного образа задайте `WEBSITE_QA_PRERENDER_IMAGE` той же ссылкой и `DOCKER_CONTEXT` с точным именем disposable Docker context; значение `default` не принимается. `TestDockerWorkerPublishesPinnedLifecycleArtifact` запускает контейнер только через run-scoped wrapper, который явно фиксирует этот context и не использует Docker credentials. Та же переменная образа используется сквозным harness `tests/qa/run-website-router-e2e.sh`.
