---
title: Hosting on fly.io
section: getting-started
summary: Running Vaquero on fly.io from the published image, with one volume, a first password, backups, upgrades and a rollback.
order: 12
---
This puts [remote access](/help/remote-access) on a host that is always on, so you don't need a tunnel from your own computer. Nothing here is needed to use Vaquero on your own computer. It uses the `fly` command line and your own fly account; Vaquero never reaches it.

Vaquero keeps everything in one SQLite file, so run exactly one machine with one volume. Never add a second machine: a first deploy can make two by default, so always deploy with `--ha=false`, and check `fly machine list` shows one. If it shows two, `fly scale count 1` takes it back to one (and destroy the extra volume).

## Launching

Copy `deploy/fly/fly.toml` from the Vaquero repository, then change `app`, `primary_region`, `VQ_PUBLIC_URL` (`https://APP.fly.dev`, or your own domain) and the `VERSION` in its `[build] image` line. Then:

    fly launch --copy-config --no-deploy
    fly volumes create vaquero_data --size 1 --region REGION
    fly deploy --ha=false
    fly machine list

`REGION` is the same as `primary_region`. `fly machine list` should show one machine; if it shows two, see above.

`VERSION` is a release number without the `v`, like `0.4.0`; `latest` follows the newest release, but name a version to know what you run. The image is published on GitHub's container registry. A new package starts private, so after the first release that has an image, the person who runs the releases makes it public once: on GitHub, open the package `vaquero` under the stazelabs organization, then Package settings, Change visibility, Public. Until then `fly deploy` can't pull it. If a release has no image (the release's image step failed), the person who runs the releases runs the "image" workflow for that release, as RELEASING.md says.

## Settings

The example sets these in its `[env]` section, and holds no secrets:

    VQ_MODE=hosted
    VQ_ADDR=0.0.0.0:8080
    VQ_DATA_DIR=/data
    VQ_PUBLIC_URL=https://APP.fly.dev
    VQ_CLIENT_IP_HEADER=Fly-Client-IP

`Fly-Client-IP` is the header fly adds with the real address, which sign-in uses to limit wrong tries per address. Any other setting, such as the keys for S3 attachment storage, goes in `fly secrets set NAME=value`, never in a `vaquero.env` on the volume.

The machine may stop when nobody is using it and starts again on the next request, which takes a moment. `fly.toml` gives it 40 seconds to stop, so open requests finish and the database is closed cleanly.

## The first password

Until a password is set, the server runs but answers only its health check; every other request gets "Hosted mode needs a password: run `vaquero password` first." After `fly deploy`, set the password on the machine:

    fly ssh console --pty -C "/vaquero password"

It asks twice, without showing what you type. The command line on the machine finds the running server and uses the token in `/data/token`; the server then starts serving without a restart. Then open your address and sign in. Make API tokens on the Admin page for agents and the command line, as in [remote access](/help/remote-access#agents-and-the-command-line).

Requests from the internet that name `localhost` as their address are refused, as any other unknown address is: only the machine itself is `localhost`.

## A custom domain

    fly certs add vaquero.example.com

Add the DNS records it asks for, set `VQ_PUBLIC_URL=https://vaquero.example.com` in `fly.toml` and deploy again. Browsers keep a separate sign-in for each address, so you sign in again.

## Backups

Fly takes a snapshot of the volume every day and keeps it five days by default; to keep more:

    fly volumes list
    fly volumes update VOLUME_ID --snapshot-retention 14

Vaquero's own snapshots, taken before anything that can't be undone, stay in `/data/backups` on the same volume, so they don't replace a copy somewhere else. To keep an export on your computer:

    fly ssh console -C "/vaquero export /data/export.tar.gz"
    fly sftp get /data/export.tar.gz
    fly ssh console -C "rm /data/export.tar.gz"

If the machine has stopped, `fly machine start MACHINE_ID` first (`fly machine list` shows its id). The export holds your whole database, so delete it from the volume once it's on your computer, as above. An export holds neither the password nor the signed-in browsers; see [Your data and backups](/help/data-and-backups).

## Upgrading

    fly deploy --ha=false --image ghcr.io/stazelabs/vaquero:VERSION

The new server saves a snapshot of the database before it migrates. Your data stays on the volume.

## Rolling back

An older Vaquero refuses a database a newer one has changed, so put the snapshot from before the upgrade back first. Restoring needs the server stopped, and a fly volume stays attached to its machine, so run the restore on that machine in place of the server, then deploy the older image. First list the snapshots while the server runs, and the machine's id:

    fly ssh console -C "/vaquero backup list"
    fly machine list

`NAME` is the snapshot from just before the upgrade. Then:

    fly machine update MACHINE_ID --image ghcr.io/stazelabs/vaquero:OLD --command "backup restore NAME" --restart no
    fly machine list
    fly deploy --ha=false --image ghcr.io/stazelabs/vaquero:OLD

The machine runs `vaquero backup restore NAME` (the image's entrypoint is `/vaquero`, so the command is its arguments) on the volume, with the same settings, and stops: wait until `fly machine list` shows it stopped, and `fly logs` says what it restored, before the deploy, which puts the server back. Anything saved after the upgrade is gone. This recipe is the one the scratch-app check verifies.
