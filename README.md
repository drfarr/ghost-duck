# ghost duck

<img src="docs/mascot.svg" alt="ghost duck mascot: a little ghost" width="120">

Anonymous, text-only chat with a random stranger, in your terminal. Messages are relayed, never stored, and fade away on screen.

```sh
go install github.com/drfarr/ghost-duck@latest
ghost-duck chat --region eu
```

No Go? Download a binary for macOS, Linux or Windows from the [latest release](https://github.com/drfarr/ghost-duck/releases/latest). No terminal? [Chat in your browser](https://drfarr.github.io/ghost-duck/chat.html): same relay, same strangers.

![Two strangers matched in Europe chat while their messages fade away, then one skips and the ghost goes back to quacking](docs/demo.gif)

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

Browsers can only connect from allowed web origins: by default the project site (`drfarr.github.io`) and `localhost`. Set your own with `--origins example.com,localhost:*` or `GHOSTDUCK_ORIGINS`. The terminal client sends no origin and can always connect.

The public relay runs on Fly.io from `fly.toml`: one machine in `lhr` that stops when idle and wakes on the next connection. Deploy with `flyctl deploy --remote-only`. Keep it to one machine, because pairs live in memory.

## How it works

- `internal/server`: the relay. It keeps one queue in arrival order, and a newcomer pairs with the longest-waiting person in a compatible region (the same region, or either side chose `any`). Text is stripped of control characters, capped at 1000 characters and rate limited. Nothing is stored or logged.
- `internal/tui`: the Bubble Tea client. While you wait, a little ghost floats and quacks; while you chat, messages fade away.
- `site`: the project site and the browser client, published to GitHub Pages from `main`. `chat.html?server=ws://localhost:7777/ws` points it at a local relay.
- `internal/proto`: the JSON messages and the region list.

```sh
go test -race ./...
```

## Licence

MIT. See [LICENSE](LICENSE).
