# ghost duck

Anonymous, text-only chat with a random stranger, in your terminal. Messages are relayed, never stored, and fade away on screen.

```sh
go install github.com/drfarr/ghost-duck@latest
ghost-duck chat --region eu
```

## Commands

| Command | What it does |
| --- | --- |
| `ghost-duck chat` | Find a stranger and chat. The default command. |
| `ghost-duck regions` | List regions with live counts of who's online and waiting. |
| `ghost-duck serve` | Run your own relay. |
| `ghost-duck version` | Print the version. |

`chat` flags:

- `--region eu`: only meet people who picked the same region. Choose from `any` (the default, which matches everyone), `eu`, `na`, `sa`, `asia`, `africa` and `oceania`. Aliases like `us` and `uk` work too. You can also set `GHOSTDUCK_REGION`.
- `--linger 90s`: how long a message stays before it fades and dissolves. `0` keeps messages.
- `--server wss://host/ws`: use a different relay. You can also set `GHOSTDUCK_SERVER`. The default is the public relay at `wss://ghost-duck.fly.dev/ws`.

Keys: `Enter` sends. `Esc` twice leaves the chat and finds someone new; after the stranger has left, once is enough. `Ctrl+C` quits.

## Run a relay

```sh
ghost-duck serve                    # :7777, or $PORT / $GHOSTDUCK_ADDR
docker build -t ghost-duck . && docker run -p 7777:7777 ghost-duck
```

Endpoints: `/ws` (chat), `/stats` (per-region counts, no identities), `/healthz`.

The public relay runs on Fly.io from `fly.toml`: one machine in `lhr` that stops when idle and wakes on the next connection. Deploy with `flyctl deploy --remote-only`. Keep it to one machine, because pairs live in memory.

## How it works

- `internal/server`: the relay. It keeps one queue in arrival order, and a newcomer pairs with the longest-waiting person in a compatible region (the same region, or either side chose `any`). Text is stripped of control characters, capped at 1000 characters and rate limited. Nothing is stored or logged.
- `internal/tui`: the Bubble Tea client. It shows a waddling ghost duck while you wait and ghost messages while you chat.
- `internal/art`: the mascot, drawn with half-block characters at any size from an embedded PNG.
- `internal/proto`: the JSON messages and the region list.

```sh
go test -race ./...
```
