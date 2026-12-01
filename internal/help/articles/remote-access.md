---
title: Remote access
section: getting-started
summary: Reaching your Vaquero from another computer or phone, behind one password, and how agents and the command line connect to it.
order: 3
---
Remote access is hosted mode: Vaquero asks for a password before it shows anything, so you can reach it from another computer or a phone. Without it, Vaquero answers only on the machine it runs on and has no sign-in. Nothing here is needed to use Vaquero on your own computer.

## Turning on remote access

First set the password, while Vaquero is still in local mode:

    vaquero password

It asks twice, without showing what you type, or reads one line from standard input. It must be at least 12 characters. It works with the server stopped, and with it running, through the local token. It can be set only on the machine Vaquero runs on: an agent, MCP and any other token are refused. Setting it signs out every browser. Do this before the next step. A hosted server with no password still starts, but serves nothing except its health check and this password setting: every page, API route and MCP call answers 503, "Hosted mode needs a password: run `vaquero password` first.", and it logs that sentence every 5 minutes. Setting the password then opens it, without a restart.

Then put two settings in the environment or in `vaquero.env` in the data directory ([where it is, and how the file works](/help/installing-and-upgrading#settings-for-the-server)):

    VQ_MODE=hosted
    VQ_PUBLIC_URL=https://your-domain

`VQ_PUBLIC_URL` is the address you will open in the browser. It must start with `https://`; `http://` is accepted only for `localhost`, `127.0.0.1` or `::1`. It has no path, query or user name.

If you create `vaquero.env`, run `chmod 600` on it right after: the server and every command refuse a file other users can read, and under `brew services` the only message is in the log.

    chmod 600 "$HOME/Library/Application Support/vaquero/vaquero.env"

(On Linux the file is `~/.local/share/vaquero/vaquero.env`.)

Restart the server so it reads the settings: `brew services restart vaquero` under Homebrew, else `vaquero stop` and any command. If it won't start, `vaquero logs` shows why.

## Through a tunnel

Vaquero needs no tunnel software: it only needs to be reachable at `VQ_PUBLIC_URL`. If your computer has no public address, a tunnel gives it one. For example, with ngrok and a static domain:

    ngrok http 7878 --url your-static-domain

A static domain keeps `VQ_PUBLIC_URL` the same from one day to the next. Behind a tunnel, every request seems to come from the tunnel, so tell Vaquero which header carries the real address, which it uses to limit wrong tries per address:

    VQ_CLIENT_IP_HEADER=X-Forwarded-For

Some hosts name it differently, such as `Fly-Client-IP` on fly. To run on fly.io instead of a tunnel, see [Hosting on fly.io](/help/hosting-on-fly).

Leave the Host header as the browser sent it: don't set the tunnel to rewrite it. Vaquero needs the public address as the Host to give the public side its secure sign-in.

The password keeps out anyone who has the address. The tunnel service carries the traffic and ends the encrypted connection, so you trust it with everything that passes through, the password included.

## Signing in

The sign-in page has one field, the password. After you sign in, Vaquero takes you to the page you asked for.

- The browser on the computer Vaquero runs on, at `127.0.0.1`, asks once as well. It keeps its own sign-in, separate from the one for your public address.
- A sign-in lasts 30 days from its last use, and at most 90 days.
- "Sign out" is the arrow button at the foot of the sidebar. "Sign out of every browser" is on [your profile](/help/your-profile) page.
- After 5 wrong tries in a minute from one address, sign-in waits a minute.
- Through the public address, sign-in also waits once there have been 30 wrong tries in a minute from anywhere. The browser on this computer, at 127.0.0.1, has its own count of 30 a minute, so a flood of guesses through the public address can't lock it out. Browsers already signed in keep working.

## Opening a page on your phone

The phone button at the right of the top bar shows a QR code of the page you're on, at your public address, with the address under it. Point your phone's camera at it to open the same page there. The code holds only the address: the phone asks for the password the first time, then stays signed in like any browser. An address too long for a code (a very long search) shows the address alone. The button appears only with remote access on, since a phone can't reach Vaquero on `127.0.0.1`.

## Agents and the command line

Pages need the password; the API needs a token. Make a token on the Admin page, on the API tokens page, then save the server on the machine that will use it:

    vaquero server new NAME https://your-domain -

The `-` reads the token from standard input. Use it with `--server NAME`, or make it the current server with `vaquero server use NAME`. `vaquero mcp` works against it too. A request with your own token and a `Vaquero-Agent` header still acts as that agent, as in local mode. See [API tokens](/help/api-tokens) and [MCP](/help/mcp).

## What is exposed

Every page, attachment, live update and the API need a sign-in or a token. Open without either: the sign-in page, `/healthz`, the static files (styles, scripts and the logo) and the [licences page](/about/licenses).

A sign-in never opens the API, and a token never opens a page.

## Backups, export and import

The password and the signed-in browsers are never exported. After importing into a hosted data directory, run `vaquero password` before the next start. An import also replaces the local token and removes every other token, so remote agents and servers saved with `vaquero server new` need a new token from the API tokens page. Restoring a backup brings back the password as it was then. See [Your data and backups](/help/data-and-backups).

## Turning it off

Remove `VQ_MODE` (and `VQ_PUBLIC_URL`) and restart the server: `brew services restart vaquero` under Homebrew, else `vaquero stop` and any command. Local mode has no sign-in and answers only on this machine. The stored password stays, unused.
