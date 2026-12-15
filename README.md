# ghost duck

Anonymous, text-only chat with a random stranger, in your terminal.

## Run it locally

```sh
go build -o bin/ghostduck .
./bin/ghostduck serve          # terminal 1: the relay, on :7777
./bin/ghostduck                # terminal 2: you
./bin/ghostduck                # terminal 3: the stranger
```

Keys: `Enter` sends, `Esc` twice leaves the chat and finds someone new (once after the stranger has left), `Ctrl+C` quits.

Point the client at another relay with `-server ws://host:7777/ws` or `GHOSTDUCK_SERVER`. Change the relay's port with `-addr` or `GHOSTDUCK_ADDR`.

## How it works

- `internal/server`: a WebSocket relay. The first person waiting is paired with the next one who arrives. Messages go straight to your partner and are never stored or logged. Text is stripped of control characters, capped at 1000 characters and rate limited (burst of 8, then 2 per second).
- `internal/tui`: a Bubble Tea client with a transcript, a typing indicator, an online count and Esc-to-skip.
- `internal/proto`: the JSON messages: `find`, `skip`, `msg`, `typing` from the client; `waiting`, `matched`, `msg`, `typing`, `left`, `online`, `error` from the server.

```sh
go test -race ./...
```
