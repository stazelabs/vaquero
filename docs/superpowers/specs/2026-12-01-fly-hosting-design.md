# Hosting on fly.io (VAQ-296, VAQ-309)

Piece 2 of remote access (2026-11-30-remote-access-design.md): the same hosted-mode build, running on fly.io. Approved with Sweep 6's plan. The one check that is not automated, a scratch fly app on the owner's own account, follows the release that carries the image; it closes VAQ-296.

## Image

The manual release workflow builds `ghcr.io/stazelabs/vaquero:{version}` and `:latest` for linux/amd64 and linux/arm64. The image is `FROM gcr.io/distroless/static-debian12:nonroot` pinned by digest (the index, so one digest serves both platforms), holds only the release binary at `/vaquero` (unpacked from the release's own archive, so the bytes are the ones the archive ships; CGO off), runs as `nonroot`, with `ENTRYPOINT ["/vaquero"]` and `CMD ["serve"]`. The workflow gets `packages: write` for its release job only, logs in to ghcr.io with the job's token, and builds with buildx; its actions are pinned by commit SHA and it gains no trigger. The Homebrew formula is unchanged.

The image step runs after the formula step, so a failed image push never blocks the formula: the job still fails, and the release record names the step that failed. A re-run of the release fails in goreleaser on the existing release, so a release whose image failed gets its image from the next release; a separate manual image workflow for an existing tag (like the formula workflow) is a follow-up if that proves too slow. A new ghcr package starts private; the owner makes it public once, in the package's settings, so `fly deploy --image` can pull it without credentials.

## Settings

All in `deploy/fly/fly.toml`'s `[env]`, no secrets there: `VQ_MODE=hosted`, `VQ_ADDR=0.0.0.0:8080`, `VQ_DATA_DIR=/data`, `VQ_PUBLIC_URL=https://{app}.fly.dev` (or the owner's domain), `VQ_CLIENT_IP_HEADER=Fly-Client-IP`. Other settings (S3 and the like) go in `fly secrets set`, never in a `vaquero.env` on the volume.

## One machine, one volume

SQLite has a single writer. `fly.toml` mounts a volume at `/data`; the docs say `fly scale count 1` and never a second machine. The machine may stop when idle and start on a request (`auto_stop_machines = "stop"`, `auto_start_machines = true`, `min_machines_running = 0`); `kill_timeout = 40` covers the server's 30 s drain. The health check is `GET /healthz`; `force_https = true`.

## First password

`fly ssh console --pty -C "/vaquero password"`: the command line on the machine uses the local token in `/data/token`. VAQ-309 makes that work on a machine that listens on every interface:

- With an unspecified bind (`0.0.0.0`, `::`, or no host) the local profile dials loopback (`127.0.0.1` or `::1`, same port), since a client can't send `Host: 0.0.0.0`.
- In hosted mode the loopback Host names (`localhost`, `127.0.0.1`, `::1`) are accepted only when the TCP peer is a loopback address. A client on the internet, or another machine on fly's private network, that sends `Host: localhost` is refused as an unknown Host is, so it never gets the loopback cookie side over plain http. The public host is accepted from any peer. Local mode binds loopback only and is unchanged.
- Already safe: the session-ancestry rule reads only a loopback peer on a non-public Host, and the client address header is trusted only on the public Host.

Known limit: behind a tunnel on the same machine (ngrok), the tunnel agent is a loopback peer, so a request through it that carries `Host: localhost` is accepted as loopback; this predates VAQ-309 and tunnels rewrite or route on Host.

Open point for the scratch check: a hosted server with no password refuses to start, so a machine started before the password is set exits at once. The docs say to run the command above as soon as the machine is up, and `fly machine restart` if it had stopped; if the scratch check shows this is unreliable, the fix is a product change (a way to set the first password without a running server), filed then.

## Backups and upgrades

The volume gets fly's daily snapshots; the docs say how to raise their retention. Vaquero's own snapshots stay in `/data/backups` as everywhere. An export to the laptop: `fly ssh console -C "/vaquero export /data/export.tar.gz"`, then `fly sftp get`. Upgrade: `fly deploy --image ghcr.io/stazelabs/vaquero:{version}`; the boot snapshot runs before migrating. An older image refuses a newer database, so a rollback restores the boot snapshot first (`vaquero backup restore`, which needs the server stopped), then deploys the older image.

## Docs

The help article "Hosting on fly.io" (launch, settings, password, custom domain, backups, upgrades, rollback), linked from remote access. `deploy/fly/fly.toml` is the example.

## Check (the acceptance criterion's scratch app)

After the merge and a release with the image, the owner runs the article's steps on a scratch fly app on their own account; nothing in the repo or a run touches their fly credentials. It verifies sign-in, a restart and an upgrade with the data kept, and the two open points above: the volume's ownership for the `nonroot` user (a fresh fly volume mounts root-owned; if Vaquero can't write `/data`, the image's user becomes root, a one-line change in the Dockerfile and its test, since the machine is already isolated) and the first password.
