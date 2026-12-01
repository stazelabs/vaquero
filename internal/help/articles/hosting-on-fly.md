---
title: Hosting on fly.io
section: getting-started
summary: Running Vaquero on fly.io from the published image, with one volume, a first password, backups, upgrades and a rollback.
order: 12
---
This puts [remote access](/help/remote-access) on a host that is always on, so you don't need a tunnel from your own computer. Nothing here is needed to use Vaquero on your own computer. It uses the `fly` command line and your own fly account; Vaquero never reaches it.

Vaquero keeps everything in one SQLite file, so run exactly one machine with one volume. Never add a second machine: `fly scale count 1` keeps it at one.

## Launching

Copy `deploy/fly/fly.toml` from the Vaquero repository, then change `app`, `primary_region` and `VQ_PUBLIC_URL` (`https://APP.fly.dev`, or your own domain). Then:

    fly launch --copy-config --no-deploy
    fly volumes create vaquero_data --size 1
    fly deploy --image ghcr.io/stazelabs/vaquero:VERSION

`VERSION` is a release number without the `v`, like `0.4.0`; `latest` follows the newest release, but name a version to know what you run. If the image won't pull, its package on GitHub is private: make it public in the package's settings.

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

A hosted server with no password refuses to start. As soon as the machine is up (start it with `fly machine restart` if it stopped), set the password on it:

    fly ssh console --pty -C "/vaquero password"

It asks twice, without showing what you type. The command line on the machine finds the server there with the token in `/data/token`. Then open your address and sign in. Make API tokens on the Admin page for agents and the command line, as in [remote access](/help/remote-access#agents-and-the-command-line).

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

An export holds neither the password nor the signed-in browsers; see [Your data and backups](/help/data-and-backups).

## Upgrading

    fly deploy --image ghcr.io/stazelabs/vaquero:VERSION

The new server saves a snapshot of the database before it migrates. Your data stays on the volume.

## Rolling back

An older Vaquero refuses a database a newer one has changed, so put the snapshot from before the upgrade back first. Restoring needs the server stopped, so stop the machine, run the restore in a one-off machine on the same volume, then deploy the older image:

    fly machine stop MACHINE_ID
    fly machine run ghcr.io/stazelabs/vaquero:OLD --volume vaquero_data:/data --env VQ_DATA_DIR=/data --restart no /vaquero backup restore NAME
    fly deploy --image ghcr.io/stazelabs/vaquero:OLD

`NAME` is the snapshot from just before the upgrade: `fly ssh console -C "/vaquero backup list"` lists them. Anything saved after the upgrade is gone.
