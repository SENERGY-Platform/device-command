# A repeated batch does not run its commands twice

`POST /commands/batch` waits for the devices up to `timeout`. A client whose
connection drops after sending, or who gives up earlier, cannot tell whether its
commands ran. Controls are not idempotent: repeating the batch switches a toggle
back or applies a setpoint step twice. An idempotency key lets the client repeat
the batch safely.

## Scope

Applies from the release that introduced it (SNRGY-4818) to `POST /commands/batch`
of both variants, cloud and gateway (`mgw-device-command` runs the same image).
Not to `POST /commands`.

## Request

| Parameter | Where | Meaning |
|---|---|---|
| `Idempotency-Key` | header | key of the batch, 1 to 255 printable ascii characters |
| `idempotency_key` | query | the same, for clients that cannot set a header; if both are sent they have to be equal |
| `idempotency_window` | query | how long a result is kept after its command finished, a Go duration (`30m`); default `idempotency_window_default`, at most `idempotency_window_max` |
| `idempotency_store_errors` | query | `true` keeps every result, `false` keeps only results with status 200; default `idempotency_store_errors_default` |

Without a key nothing changes: every command runs and the other parameters are
not read. An invalid key or parameter is answered with 400 before anything runs.

Configuration, all in `config.json` and as environment variables:

| Field | Default |
|---|---|
| `idempotency_window_default` | `1h` |
| `idempotency_window_max` | `1h` |
| `idempotency_store_errors_default` | `true` |

The service refuses to start if the default exceeds the maximum.

## The key belongs to each command, not to the batch

The client sends one key per batch. Internally every command of the batch gets
its own key: a sha256 over the user, the batch key and the command after its
aspects were folded (`idempotencyKey` in `pkg/command/idempotency.go`). Results
are kept per command. That gives three properties:

- A repeated batch may contain fewer or more commands. Commands that already ran
  get their stored result, new ones run.
- Two equal commands in one batch run once, as they did before.
- Another user with the same key gets their own commands; nobody can read the
  results of somebody else.

`timeout` and `prefer_event_value` are not part of the key. A control that is
repeated with a different timeout still finds its result.

## Repetition while the first run is running

The second request waits for the result of the first and answers with it. It
does not wait past its own connection. The first run does not depend on its
connection either: with a key the commands run on a context without cancellation
(`context.WithoutCancel`), so a client that drops the connection leaves a
complete result for its repetition instead of one cut short.

## Errors

By default every result is kept, also 408 and 500. That is the safe choice for
controls: after a 408 or a connector error the command may have reached the
device.

With `idempotency_store_errors=false` a result other than 200 reaches only the
requests that wait for it, and a later repetition runs the command again. That
suits commands that failed before anything was sent, for example when the device
could not be loaded. The service does not tell these from errors after sending;
a client that sets the flag also repeats controls that timed out.

## Limits

- **The store is in the process.** A restart or deploy forgets every key, and a
  repetition runs again.
- **One instance.** With several replicas a repetition only finds its result on
  the replica that ran it. The cloud runs one replica (rancher-2-defs
  `commands/commands/app/device.yaml`). Scaling needs either routing by key, for
  example Kong `hash_on: header`, or a shared store behind `IdempotencyStore`.
  Such a store has to make `Claim` atomic across instances and let a claim lapse
  after its lease (timeout plus one minute), so that an instance that died while
  running does not block the key until the window ends.
- **Gateway and cloud are separate.** A key sent to the gateway does not protect
  a fallback to the cloud: if the gateway switched and the answer was lost, the
  cloud switches again.
- **A device group is one command.** A batch element with `group_id` gets one
  key, and its result is stored when every device of the group has answered or
  timed out. Within one process that is enough: a repetition waits for the
  running group and sends nothing. With a shared store it is not. If the
  instance running the group dies halfway, no other instance knows which devices
  already switched, and once the lease lapses a repetition sends to the whole
  group again. Before scaling with a shared store, the devices of a group should
  be claimed and stored one by one (`GroupCommand` in
  `pkg/command/groupcommand.go` runs them in parallel already).

## Rejected alternatives

- **A key per batch element (`id` in each command).** Two elements of one batch
  could carry the same id with different commands, and a repetition could send
  a different command under an id already used. Both would need rules of their
  own. A key per batch with internal keys per command derived from the command
  itself has neither problem.
- **Storing the answer of the whole batch.** A repetition with fewer or more
  commands would then either be rejected or run everything again. Per-command
  results let it run only the new ones.
- **422 for a repeated key with a different body**, as the IETF draft for the
  header proposes. With per-command keys a changed body is not a conflict: equal
  commands get their result, new ones run.
- **Cutting a window above the maximum down silently.** The client would get
  less protection than it asked for without noticing; 400 tells it.

## Where to look

- `pkg/api/commands.go`, `readIdempotency` — header, query and validation
- `pkg/command/idempotency.go` — key derivation, `runIdempotent`, the store interface and the memory store
- `pkg/command/batch.go` — where each command takes the idempotent path
- `pkg/tests/command_test.go`, subtest `batch with an idempotency key ...` — the run counted at the connector mock
