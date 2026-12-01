# Installing the VFD relay on the wallet server

**Who this is for:** whoever has root on the wallet server (the server whose
address VFD accepts). It takes about 30 minutes. You don't need to know the
cooperative's code. Why the relay exists is in `README.md` beside this file.

**What it changes on the wallet server:** it adds one small service of its own
(`argon-vfd-proxy`, on 127.0.0.1:8095 only), its own folders, and one site on
port 8443 in the web server that is already there. **It does not read, change
or restart anything of the wallet's apps.** If any step fails, stop and send
the cooperative the step number and the output. Do not work around it.

## First: which web server holds ports 80 and 443?

```
sudo ss -ltnp | grep -E ':(80|443)\b'
```

- **Caddy** (the wallet server as it was found on 2026-11-30): use
  `--front caddy`. The relay's site goes in a file of its own,
  `/etc/caddy/argon-vfd-proxy.caddy`, which the wallet's Caddyfile imports
  with **one line that you add by hand**. The script never edits the
  Caddyfile. Caddy gets and renews the certificate itself, so certbot isn't
  needed.
- **nginx**: use `--front nginx`. It needs certbot (`apt-get install certbot`).

Never install the other one alongside: both would want port 80.

## Before you start, you need

1. **Root (sudo)** on the wallet server.
2. **A DNS name for the relay**, for example `vfd-relay.example.com`, with an
   A record pointing at the wallet server's public address. Check it with
   `dig +short vfd-relay.example.com`. It must print the wallet server's
   address.
3. **Port 80 open to the internet** on the wallet server, for Let's Encrypt.
   It must stay open, because the certificate renews every 60 to 90 days
   through it.
4. **TCP 8443 open to `54.85.168.60/32` only** in the wallet server's security
   group. That address is the cooperative's server. Nothing else may reach
   8443.
5. **Three values you will type in.** You type each one at a hidden prompt.
   Never put them in a file, an email or a chat.
   - `VFD_BASE_URL`: VFD's base URL, the same one the wallet uses, including
     the wallet path (`https://…/vtech-wallet/api/v2/wallet2`), with no
     trailing slash.
   - `VFD_ACCESS_TOKEN`: VFD's access token, the same one the wallet uses,
     on its own (no `Bearer`, no quotes). After this the relay holds it, and
     the cooperative's server no longer does.
   - `PROXY_KEYS`: a new signing key. You make it in step 3 below.
6. **The relay folder, with its binary.** On any machine with Go, from the
   cooperative's repository at the commit you were told to install:

   ```
   GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o deploy/vfd-proxy/vfd-proxy ./cmd/vfd-proxy
   ```

   The build is reproducible: the same commit gives the same SHA-256 on any
   machine. Copy the whole `deploy/vfd-proxy/` folder to the server:

   ```
   scp -i <key> -r deploy/vfd-proxy <user>@<wallet-server>:~/vfd-proxy
   ```

   Then check it on the server. `sha256sum ~/vfd-proxy/vfd-proxy` must match
   the build. `grep -c $'\r' ~/vfd-proxy/install.sh` must print `0`: a Windows
   line ending breaks the script. (`.gitattributes` keeps this folder's files
   in Unix line endings on every checkout.)

## Steps (on the wallet server)

```
cd ~/vfd-proxy
```

**1. VFD's address.**

```
sudo bash install.sh --set VFD_BASE_URL
```

Type it at the prompt; nothing is shown. An empty answer writes nothing, and
neither does a value of the wrong shape (a URL not https, or ending in `/`; a
key not 64 lowercase hex characters; a token with a space or quotes): the
script says what is wrong without showing the value. Once the relay is
installed, every `--set` restarts it and checks it answers, because the relay
reads its file only when it starts.

**2. VFD's token.**

```
sudo bash install.sh --set VFD_ACCESS_TOKEN
```

Check it without showing it:

```
sudo awk -F= '/^VFD_ACCESS_TOKEN=/{v=substr($0,index($0,"=")+1); print "length", length(v)}' /etc/argon-vfd-proxy/proxy.env
```

**3. The signing key.** Make it:

```
openssl rand -hex 32
```

Then enter it:

```
sudo bash install.sh --set PROXY_KEYS
```

The cooperative's server needs **the same key** (it goes in its `deploy.env`
as `VFD_PROXY_KEY`). Pass it over the channel you already use for passwords,
then clear your terminal. This key is the only secret that leaves this server.
The cooperative types it at a hidden prompt there and checks that both
servers hold the same key (`deploy/README.md`, "The wallet: the system that pays").

**4. Install the relay.** Use your DNS name. With Caddy:

```
sudo bash install.sh --front caddy --domain vfd-relay.example.com
```

This installs and starts the relay, and checks that it refuses an unsigned
call as its own:

```
  ok  argon-vfd-proxy active, refusing an unsigned call as its own
  ok  /etc/caddy/argon-vfd-proxy.caddy written (the relay's own file)
```

Caddy has not been touched yet. The script stops and prints the one line
the Caddyfile needs.

**5. (Caddy only) The import line, by hand.** Back up the Caddyfile, then add
this line at the **end** of `/etc/caddy/Caddyfile`, on its own line:

```
import /etc/caddy/argon-vfd-proxy.caddy
```

**6. Run step 4's command again.** Now Caddy checks the whole config before
reloading. If Caddy refuses it, nothing is reloaded and the wallet runs on as
it was; remove the line to go back. If it reloads, the script waits for the
certificate (up to two minutes) and checks the door:

```
  ok  Caddy accepts the whole config
  ok  Caddy reloaded through its admin port, and active
  ok  Caddy serves vfd-relay.example.com:8443 with a valid certificate and refuses every address but 54.85.168.60
```

The reload goes through Caddy's admin port (`caddy reload`), as the unit's
own reload does, but not through systemd. On the wallet server
`systemctl reload caddy` failed with `226/NAMESPACE`: the running Caddy's
private `/tmp` had been removed, so every reload through systemd fails until
Caddy is restarted once. The script says so if it finds that.

With nginx, step 4 does everything in one run (site, certificate, checks),
and step 5 doesn't apply.

## Check it (2 minutes)

From the wallet server:

```
systemctl is-active argon-vfd-proxy          # prints: active
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8095/account/enquiry   # prints: 401
sudo tail -n 2 /var/log/argon-vfd-proxy/requests.log
```

The last line of the log should be your 401 call, refused as `bad_signature`.
Any field with "bvn" in its name is always shown redacted in this log.

From any machine **other than** the cooperative's server, the relay should not
answer at all (the security group drops it):

```
curl -m 5 https://vfd-relay.example.com:8443/account/enquiry   # times out
```

## Send back to the cooperative

- The relay's DNS name.
- The output of step 6 (or step 4 with nginx).
- Confirmation that the signing key was passed over (not the key itself).

The cooperative then does the rest on its own server: it points at the relay,
removes the VFD token from its own configuration, and makes the first signed
call. VFD stays switched off until the cooperative's reviewer says to switch it
on.

## If you need to undo it

Stop the relay:

```
sudo systemctl disable --now argon-vfd-proxy
```

With Caddy, remove the import line from `/etc/caddy/Caddyfile`, then:

```
sudo caddy validate --config /etc/caddy/Caddyfile && sudo systemctl reload caddy
```

With nginx:

```
sudo rm /etc/nginx/sites-enabled/argon-vfd-proxy && sudo nginx -t && sudo systemctl reload nginx
```

Remove the 8443 rule from the security group too. `/etc/argon-vfd-proxy/proxy.env`
still holds the VFD token, readable only by root. Delete it if the relay is not
coming back.

## Later

- **Updating the relay:** copy the new binary into the folder, then run step 4
  again. The secrets are kept.
- **Changing the signing key:** see "Rotating the key" in `README.md`.
- **The clocks:** the cooperative watches the relay's clock and alerts at 10
  seconds of drift. Keep NTP (chrony or systemd-timesyncd) running on this
  server.
