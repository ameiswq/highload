# SIS #4 — что делать по шагам (Windows, PowerShell)

Всего около 40–60 минут. Все команды выполняйте в PowerShell **в папке проекта** (там, где `go.mod`).

---

## Шаг 0. Подготовка Docker Desktop (один раз)

1. Docker Desktop → **Settings → Resources**: дайте Docker **6 CPU и 8 GB памяти** (или сколько есть, но не меньше 4 CPU / 6 GB). Нажмите Apply & restart.
2. **Settings → Kubernetes** → включите **Enable Kubernetes**. Если спрашивает тип кластера, выберите **kubeadm** (не kind). Apply. Подождите, пока внизу появится зелёное «Kubernetes running».
3. Проверка:
   ```powershell
   kubectl get nodes
   ```
   Должна быть строка `docker-desktop   Ready`.

## Шаг 1. Скопировать файлы в проект

Распакуйте zip и скопируйте всё содержимое в папку вашего проекта с заменой файлов. Ваши `.env` и `certs` не трогаются.

Потом скачайте новые библиотеки (Redis и Kafka):
```powershell
go mod tidy
```

## Шаг 2. Собрать Docker-образ

```powershell
docker build -t polls-voting:1.0 .
```
Первая сборка занимает несколько минут. В конце должно быть `naming to docker.io/library/polls-voting:1.0`.

## Шаг 3. Установить metrics-server (нужен для HPA)

```powershell
kubectl apply -f https://github.com/kubernetes-sigs/metrics-server/releases/latest/download/components.yaml
kubectl patch deployment metrics-server -n kube-system --type=json --patch-file k8s/metrics-server-patch.json
```
Через 1–2 минуты проверьте: команда `kubectl top nodes` должна показать CPU и память, а не ошибку.

## Шаг 4. Запустить базу, Redis и Kafka

```powershell
kubectl create configmap db-init --from-file=migrations/001_init.sql
kubectl apply -f k8s/postgres.yaml -f k8s/redis.yaml -f k8s/kafka.yaml
kubectl get pods -w
```
Ждите, пока у всех трёх в колонке READY будет `1/1` (Postgres создаёт 500 000 тестовых пользователей, это ~1 минута). Выйти из ожидания: **Ctrl+C**.

## Шаг 5. Запустить сервис, worker и автомасштабирование

```powershell
kubectl apply -f k8s/api.yaml -f k8s/worker.yaml -f k8s/hpa.yaml
kubectl get pods
```
Должно быть 2 пода `polls-api-...` и 1 `polls-worker-...` в статусе Running.

Проверка, что всё работает:
```powershell
curl.exe http://localhost:30080/health/db
curl.exe http://localhost:30080/v1/polls/1/results
kubectl get hpa
```
- `health/db` → `{"database":"connected"}`;
- results → JSON с 4 вариантами;
- в `kubectl get hpa` в колонке TARGETS через минуту должно быть `cpu: 1%/50%`, а не `<unknown>`.

**Сделайте скриншоты** `kubectl get pods` и `kubectl get hpa`, они пригодятся для отчёта.

## Шаг 6. Нагрузочный тест (~6 минут)

Откройте **второе окно** PowerShell в той же папке и запустите мониторинг:
```powershell
mkdir benchmarks/results -Force
powershell -ExecutionPolicy Bypass -File benchmarks/monitor.ps1
```

В **первом окне** запустите тест:
```powershell
k6 run --summary-export=benchmarks/results/sis4-load.json benchmarks/sis4_load.js | Tee-Object benchmarks/results/sis4-load.txt
```
Пока идёт тест, можно смотреть, как растёт число подов: `kubectl get hpa`.

Когда k6 закончит, остановите мониторинг во втором окне (**Ctrl+C**) и сохраните логи API:
```powershell
kubectl logs deployment/polls-api --tail=200 > benchmarks/results/api-logs.txt
```

Красные строки и ✗ в k6 на последних этапах — **это нормально**. Нагрузка специально растёт, пока что-то не сломается: это и есть узкое место, которое нужно описать.

## Шаг 7. Тест устойчивости (~3 минуты)

Подождите 2–3 минуты, пока поды вернутся к 2. Потом в первом окне:
```powershell
k6 run --summary-export=benchmarks/results/sis4-resilience.json benchmarks/sis4_resilience.js | Tee-Object benchmarks/results/sis4-resilience.txt
```
Во втором окне, пока тест идёт, по часам:
```powershell
# через 30 секунд после старта: выключаем Redis
kubectl scale deployment redis --replicas=0
# ещё через 30 секунд: включаем
kubectl scale deployment redis --replicas=1
# ещё через 30 секунд: выключаем Kafka
kubectl scale deployment kafka --replicas=0
# ещё через 30 секунд: включаем
kubectl scale deployment kafka --replicas=1
```
После теста:
```powershell
kubectl logs deployment/polls-api --tail=300 | Select-String "circuit|redis|kafka" > benchmarks/results/resilience-logs.txt
```

## Шаг 8. Отчёт

Пришлите мне эти файлы из `benchmarks/results/`:
- `sis4-load.txt`
- `monitor.txt`
- `sis4-resilience.txt`
- `resilience-logs.txt`

По ним я заполню пропуски `___` в `REPORT_SIS4.md` и напишу анализ узкого места. Потом сделайте коммит и push в GitHub.

## Если что-то не работает

| Проблема | Что делать |
|---|---|
| Под `polls-api` в `CrashLoopBackOff` первые минуты | Нормально, если Postgres ещё запускался. Подождите. Если не проходит: `kubectl logs deployment/polls-api` |
| `ErrImagePull` / `ImagePullBackOff` у polls-api | Образ не виден кластеру. Проверьте, что выбран kubeadm, а не kind, и повторите шаг 2 |
| `kubectl get hpa` показывает `<unknown>` | Не работает metrics-server, повторите шаг 3 и подождите 2 минуты |
| Поменяли код и надо перезапустить | `docker build -t polls-voting:1.0 .` и потом `kubectl rollout restart deployment polls-api polls-worker` |
| Начать заново с чистой базой | `kubectl delete -f k8s/` и `kubectl delete configmap db-init`, потом шаги 4–5 |
| Локальный запуск как в SIS #2 (HTTPS) | теперь по умолчанию HTTP на 8080. Для HTTPS: `$env:PORT="8443"; $env:TLS_CERT="certs/localhost.pem"; $env:TLS_KEY="certs/localhost-key.pem"; go run ./cmd/server` |

---

# Что вы сделали, простыми словами (для защиты)

**Кэш (Redis, cache-aside).** Чтение результатов: сначала смотрим в Redis. Если там есть, отдаём сразу. Если нет, читаем из PostgreSQL и кладём в Redis на 2 секунды. 2 секунды взяты из SIS #1: «результаты обновляются в течение 2 секунд». Код: `GetResults` в `internal/service/poll_service.go`.

**Kafka (асинхронная обработка).** После сохранения голоса сервис отправляет в Kafka сообщение «голос принят» (топик `votes`). Отдельная программа worker (`cmd/worker/main.go`) читает эти сообщения и удаляет старые результаты из кэша, чтобы следующее чтение взяло свежие цифры из базы. Голосующий не ждёт этой работы.
- **Ключ сообщения = id опроса.** Все голоса одного опроса попадают в одну партицию и обрабатываются по порядку (лекция 9).
- **acks=all.** Kafka подтверждает запись, только когда она сохранена (лекция 9).
- **At-least-once.** Worker подтверждает (commit) сообщение только после обработки. Если упадёт, обработает сообщение ещё раз. Это безопасно, потому что удалить ключ дважды — то же самое, что удалить один раз (идемпотентный consumer, лекция 9).
- **Слабое место, которое надо уметь назвать: dual write.** Голос пишется в базу, а потом отдельно в Kafka. Если Kafka упала между этими шагами, событие потеряется (голос при этом сохранён). Правильное решение — **transactional outbox** (лекция 9): событие пишется в таблицу outbox в той же транзакции, а отдельный процесс пересылает его в Kafka. Я его не делала, чтобы не усложнять.

**Устойчивость:**
- **Таймауты:** Redis 100 мс, Kafka 1 с, обработчики 2–5 с. Медленная зависимость не подвешивает запрос.
- **Circuit breaker** (`internal/resilience/circuit_breaker.go`): после 5 ошибок подряд Redis или Kafka не вызываются 10 секунд (состояние «open»). Потом пробуем снова («half-open»). Это как автомат в электрощитке.
- **Fallback:** Redis не работает — читаем из PostgreSQL; Kafka не работает — голос всё равно принимается.
- **Retries с тем же idempotency key** — из SIS #2 (клиент).
- **Graceful shutdown:** когда Kubernetes удаляет под (например, HPA уменьшает число подов), сервер дорабатывает текущие запросы, а не обрывает их.
- **Readiness / liveness probes:** Kubernetes отправляет запросы только в под, у которого есть связь с базой, и перезапускает зависший под.

**Kubernetes и HPA.** Сервис упакован в Docker-образ и запущен как Deployment из 2 подов. HPA (`k8s/hpa.yaml`) следит за средней загрузкой CPU подов. Если больше 50% от запрошенного (250m = четверть ядра), добавляет поды, максимум 6. Если нагрузка падает, убирает до 2. Сервис можно копировать, потому что он stateless: всё состояние хранится в Postgres, Redis и Kafka.

**Пул соединений:** по 10 соединений к базе на под, 6 подов × 10 = 60, это меньше `max_connections = 200` (лекция 7).

**Узкое место** — компонент, который первым упирается в свой предел. Обычно это видно так: у него CPU на пределе лимита, а p99 и ошибки растут именно с этого этапа. В нашей схеме вероятные кандидаты:
- **PostgreSQL**: каждый голос — это транзакция с блокировкой строки счётчика;
- **поды API**, если HPA уже на максимуме 6;
- **сам ноутбук**: k6 и весь кластер делят одни и те же ядра.

Что именно оказалось узким местом, станет видно по вашим замерам.
