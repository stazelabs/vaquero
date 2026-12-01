# Hosting on fly.io (VAQ-296, VAQ-309)

Piece 2 of remote access (2026-11-30-remote-access-design.md): the same hosted-mode build, running on fly.io. Approved with Sweep 6's plan. The one check that is not automated, a scratch fly app on the owner's own account, follows the release that carries the image; it closes VAQ-296.

## Image

The manual release workflow builds `ghcr.io/stazelabs/vaquero:{version}` and `:latest` for linux/amd64 and linux/arm64. The image is `FROM gcr.io/distroless/static-debian12` pinned by digest (the index, so one digest serves both platforms), holds only the release binary at `/vaquero` (unpacked from the release's own archive, so the bytes are the ones the archive ships; CGO off), runs as root (`USER 0`: a fly volume mounts root-owned, so a non-root user could not write `/data`, and the machine is its own VM), with `ENTRYPOINT ["/vaquero"]` and `CMD ["serve"]`. The workflow gets `packages: write` for its release job only, logs in to ghcr.io with the job's token, and builds with buildx; its actions are pinned by commit SHA and it gains no trigger. The Homebrew formula is unchanged.

The image step runs after the formula step, so a failed image push never blocks the formula: the job still fails, and the release record names the step that failed. A re-run of the release fails in goreleaser on the existing release, so a release whose image failed gets it from the manual `image` workflow (`workflow_dispatch`, input `tag`, like the formula workflow), which downloads the release's archives and runs the same `scripts/build-image.sh`. A new ghcr package starts private; the owner makes it public once, in the package's settings, so `fly deploy --image` can pull it without credentials.

## Settings

All in `deploy/fly/fly.toml`'s `[env]`, no secrets there: `VQ_MODE=hosted`, `VQ_ADDR=0.0.0.0:8080`, `VQ_DATA_DIR=/data`, `VQ_PUBLIC_URL=https://{app}.fly.dev` (or the owner's domain), `VQ_CLIENT_IP_HEADER=Fly-Client-IP`. Other settings (S3 and the like) go in `fly secrets set`, never in a `vaquero.env` on the volume.

## One machine, one volume

SQLite has a single writer. `fly.toml` mounts a volume at `/data`; the docs and `fly.toml` say to deploy with `--ha=false` (a first deploy may otherwise make two machines, each with its own database, a silent split) and to check `fly machine list` shows one; `fly scale count 1` takes it back. The machine may stop when idle and start on a request (`auto_stop_machines = "stop"`, `auto_start_machines = true`, `min_machines_running = 0`); `kill_timeout = 40` covers the server's 30 s drain. The health check is `GET /healthz`, which hosted mode answers to any Host (fly's check names the machine's private address; the answer reveals nothing); `force_https = true`. `fly.toml` names the image in `[build] image`, so a launch needs no Dockerfile.

## First password

`fly ssh console --pty -C "/vaquero password"`: the command line on the machine uses the local token in `/data/token`. VAQ-309 makes that work on a machine that listens on every interface:

- With an unspecified bind (`0.0.0.0`, `::`, or no host) the local profile dials loopback (`127.0.0.1` or `::1`, same port), since a client can't send `Host: 0.0.0.0`.
- In hosted mode the loopback Host names (`localhost`, `127.0.0.1`, `::1`) are accepted only when the TCP peer is a loopback address. A client on the internet, or another machine on fly's private network, that sends `Host: localhost` is refused as an unknown Host is, so it never gets the loopback cookie side over plain http. The public host is accepted from any peer. Local mode binds loopback only and is unchanged.
- Already safe: the session-ancestry rule reads only a loopback peer on a non-public Host, and the client address header is trusted only on the public Host.

Known limit: `Fly-Client-IP` is trusted on the public Host from any peer, so a machine in the same fly organization that reaches the app over fly's private network can set it and get five tries a minute for each address it invents; the global cap of 30 a minute still holds, so the risk is low and limited to the organization.

Known limit: behind a tunnel on the same machine (ngrok), the tunnel agent is a loopback peer, so a request through it that carries `Host: localhost` is accepted as loopback; this predates VAQ-309 and tunnels rewrite or route on Host.

A hosted server with no password no longer exits (VAQ-296 ruling): it starts waiting. It logs "Hosted mode needs a password: run `vaquero password` first." at startup and every 5 minutes, answers `/healthz` 200 and `PUT /api/v1/me/password` (local token only, as ever), and answers everything else, a valid token and `/mcp` included, with 503 and that sentence as plain text: no page, no sign-in page, no session cookie. When the password route answers 204 the server switches to the normal hosted router without a restart; a request in flight finishes on the handler it began on. So the first run is `fly deploy`, then `fly ssh console --pty -C "/vaquero password"` (the command reaches the running server through the route). The normal router is unchanged, and `TestEveryWebRouteNeedsSignIn` still walks it.

## Backups and upgrades

The volume gets fly's daily snapshots; the docs say how to raise their retention. Vaquero's own snapshots stay in `/data/backups` as everywhere. An export to the laptop: `fly ssh console -C "/vaquero export /data/export.tar.gz"`, then `fly sftp get`. Upgrade: `fly deploy --image ghcr.io/stazelabs/vaquero:{version}`; the boot snapshot runs before migrating. An older image refuses a newer database, so a rollback restores the boot snapshot first (`vaquero backup restore`, which needs the server stopped), then deploys the older image: `fly machine update MACHINE_ID --image …:OLD --command "backup restore NAME" --restart no` runs the restore on the machine that holds the volume (a volume stays attached to its machine, so a one-off machine can't mount it), then `fly deploy --ha=false --image …:OLD`.

## Docs

The help article "Hosting on fly.io" (launch, settings, password, custom domain, backups, upgrades, rollback), linked from remote access. `deploy/fly/fly.toml` is the example.

## Check (the acceptance criterion's scratch app)

After the merge and a release with the image, the owner runs the article's steps on a scratch fly app on their own account; nothing in the repo or a run touches their fly credentials. It verifies sign-in, a restart and an upgrade with the data kept, and the first password and the rollback recipe, which no test reaches.
