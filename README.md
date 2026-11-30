# mikrotik-hotspot-auth

"Sign in with Google" for a MikroTik guest hotspot.

A Go service runs in a [RouterOS container](https://help.mikrotik.com/docs/display/ROS/Container) on the router and creates guest accounts in User Manager.
Anyone with a Google account can sign in, but sign-in creates a disabled account.
The guest gets no internet access until you enable that account in User Manager.
Until then, the guest can reach only the sign-in service and the Google hosts in the walled garden.

The examples use `wifi.example.com` for the service, `10.0.20.6` for the container, `10.0.20.1` for the router, and `10.0.4.0/24` for the guest network.
Replace them with your own values.

## How sign-in works

1. The hotspot redirects the guest to `login.html`, which has a **Sign in with Google** button.
2. The button opens `https://wifi.example.com/start`. The service starts the OAuth authorization-code flow with PKCE.
3. Google redirects back to `/callback`. The service exchanges the code and checks the ID token.
4. The service looks up the guest's email in User Manager over the REST API:
	- If the user doesn't exist, it creates a disabled user and sends a Home Assistant notification.
	- If the user is disabled, it shows a "waiting for approval" page.
	- If the user is enabled, it sets a new one-time password and redirects the browser to the hotspot login URL with the user name and password.
5. The hotspot checks the credentials against User Manager over RADIUS and lets the guest online.

The User Manager user name is the guest's verified email address in lower case.
An approved guest taps the button again on each visit and gets a new one-time password.

To approve a guest, enable the user:

```
/user-manager/user/set [find name="guest@gmail.com"] disabled=no
```

You can also add and enable an email address before the guest signs in.
To revoke access, disable the user. The guest's next login fails.

## Requirements

- RouterOS 7.6 or later with the `container` and `user-manager` packages, and container mode enabled (`/system/device-mode/print` shows `container: yes`).
- A hotspot that authenticates against User Manager over RADIUS.
- An ext4 disk mounted at `/storage`.
- A bridge named `bridge-containers`. The scripts attach the container's veth to it.
- `bridge-containers` in the `mgmt` interface list, so the container can reach the REST API on port 80. The service uses the plain-HTTP `www` service for REST.
- A Google OAuth client of type **Web application**.
- A Route 53 hosted zone for `DOMAIN`, and an IAM user with the policy in the [mikrotik-nginx README](https://github.com/n4tash4/mikrotik-nginx#iam-policy).
- To build: Go 1.26 or later, Docker with Buildx, and `skopeo`.

## Build

```sh
./build.sh    # writes hotspot-auth-arm64.tar
```

`build.sh` compiles a static arm64 binary on the build host and copies it into a `FROM scratch` image.
The image has no shell and no SSH server, so `/container/shell` does not work. Read the container log instead.
The binary embeds the CA roots and the time zone data. The container is not privileged.

The service gets its TLS certificate itself, with [lego](https://go-acme.github.io/lego/) and DNS-01 through Route 53.
The ACME account and the certificate live in `/data`. Without the mount, every restart requests a new certificate, and you can hit Let's Encrypt rate limits.

## Paths on the router

| Path | Purpose |
|---|---|
| `/storage/hotspot-auth-arm64.tar` | Image file. |
| `/storage/containers/hotspot-auth` | Container root-dir. RouterOS deletes it when you remove the container. |
| `/storage/container-data/hotspot-auth/data` | Mounted at `/data`. The ACME account and the certificate. |

## Environment variables

`rsc/01-router-hotspot-auth.rsc` sets the non-secret variables, and also `TZ`, in the `hotspot-auth` env list. `rsc/secrets.local.rsc` sets the secrets.

| Variable | Required | Default | Description |
|---|---|---|---|
| `DOMAIN` | Yes | | Public name of the service, for example `wifi.example.com`. |
| `ROUTER_URL` | Yes | | RouterOS REST base URL, for example `http://10.0.20.1`. |
| `ROUTER_USER` | Yes | | RouterOS user for the REST API. Never use `admin`. |
| `ROUTER_PASSWORD` | Yes | | Password for `ROUTER_USER`. Keep it in `rsc/secrets.local.rsc`. |
| `GOOGLE_CLIENT_ID` | Yes | | OAuth client ID. |
| `GOOGLE_CLIENT_SECRET` | Yes | | OAuth client secret. Keep it in `rsc/secrets.local.rsc`. |
| `LE_EMAIL` | Yes, unless `TLS_DISABLED=Y` | | Let's Encrypt account email. |
| `AWS_ACCESS_KEY_ID` | Yes, unless `TLS_DISABLED=Y` | | IAM key for DNS-01. Keep it in `rsc/secrets.local.rsc`. |
| `AWS_SECRET_ACCESS_KEY` | Yes, unless `TLS_DISABLED=Y` | | IAM secret. Keep it in `rsc/secrets.local.rsc`. |
| `AWS_DEFAULT_REGION` | Yes, unless `TLS_DISABLED=Y` | | For example `us-east-1`. You can set `AWS_REGION` instead. |
| `BASE_URL` | No | `https://<DOMAIN>` | External URL, without a trailing slash. |
| `HOTSPOT_LOGIN_URL` | No | `http://login.guest.lan/login` | Hotspot login URL. `login.guest.lan` is the hotspot's DNS name. |
| `LOGIN_METHOD` | No | `get` | `get` redirects with the credentials in the query string. `post` sends a form that submits itself. |
| `UM_GROUP` | No | `guests` | User Manager group for new users. |
| `UM_PROFILE` | No | `guest-basic` | User Manager profile for new users. |
| `UM_SHARED_USERS` | No | `2` | `shared-users` for new users, which is the number of devices per account. |
| `HOTSPOT_PASSWORD_KEY` | Yes | | Secret, at least 32 characters. Each approved account's hotspot password is derived from it, so it stays the same across sign-ins. |
| `REMEMBER_DEVICES` | No | `true` | Register an approved guest's device MAC so the hotspot logs it in by itself next time. |
| `HA_WEBHOOK_URL` | No | | Home Assistant webhook. If you leave it unset, the service sends no notifications. The webhook ID is a secret. Keep it in `rsc/secrets.local.rsc`. |
| `MAX_NEW_USERS_PER_HOUR` | No | `30` | Limit on new pending users per hour. |
| `STAGING` | No | `N` | `Y` uses the Let's Encrypt staging CA. Browsers don't trust its certificates. |
| `DATA_DIR` | No | `/data` | Directory for the ACME account and the certificate. |
| `HTTPS_ADDR` | No | `:443` | HTTPS listen address. |
| `HTTP_ADDR` | No | `:80` | HTTP listen address. It redirects to HTTPS and serves `/healthz`. |
| `TLS_DISABLED` | No | `N` | `Y` serves plain HTTP with no certificate. Use it only for testing. |
| `ACME_DNS_RESOLVERS` | No | `1.1.1.1:53,8.8.8.8:53` | Resolvers that lego uses to check DNS-01 propagation. |

If a required variable is missing, the service logs every missing name and exits.

## Ports

| Port | Use |
|---|---|
| 443/tcp | Sign-in flow. |
| 80/tcp | Redirect to HTTPS, and `/healthz`. |

## Deploy

1. In the Google Cloud console, create an OAuth client of type **Web application** with the redirect URI `https://wifi.example.com/callback`.
	Set the consent screen to **External** and publish it. In testing mode, only listed test users can sign in. The scopes `openid`, `email`, and `profile` need no Google verification.
2. Build the image and upload it:

	```sh
	./build.sh
	scp -O hotspot-auth-arm64.tar admin@<router>:storage/
	```

3. Copy `rsc/secrets.local.rsc.example` to `rsc/secrets.local.rsc` and fill it in. Git ignores `rsc/secrets.local.rsc`.
	The file also creates the REST API user and its group. The group allows REST read and write only, and the user can log in only from the container's address.
4. In `rsc/01-router-hotspot-auth.rsc` and `rsc/02-router-hotspot-integration.rsc`, replace the example addresses and names. Run `/interface/veth/print` and pick a free container address. Set the `address=` value of the REST user in `rsc/secrets.local.rsc` to the same address.
5. Upload the `rsc` files and import them on the router in this order:
	1. `rsc/secrets.local.rsc`
	2. `rsc/01-router-hotspot-auth.rsc`, which creates the veth, the env and mount lists, and the container, then starts the container.
	3. `rsc/02-router-hotspot-integration.rsc`, which adds the split DNS entry, the walled garden, and the firewall rules.

	If RouterOS does not create the mount source, run `/file/add name=storage/container-data/hotspot-auth/data type=directory` first.
	The container must finish extracting the image before it starts. If `/container/start` fails, wait until `/container/print` shows `stopped`, then start it again.
6. Upload the login page:

	```sh
	scp -O hotspot/login.html admin@<router>:hotspot/
	```

7. Optional: in Home Assistant, create an automation with a **Webhook** trigger and put its URL in `HA_WEBHOOK_URL`.
	The service posts JSON with the fields `event`, `provider`, `email`, `name`, `mac`, `ip`, `new`, and `time`.

### Firewall and DNS rules

`rsc/02-router-hotspot-integration.rsc` does not use `/ip/hotspot/walled-garden`.
The hotspot redirects unauthenticated HTTPS (port 443) to its proxy with a dst-NAT rule, and its `hs-unauth` chain drops other forwarded traffic.
Google and the sign-in container must skip both. The script does this with one address list, `hotspot-walled`, and three rules added with `place-before=0`, so they sit ahead of the dynamic hotspot rules:

1. A dst-NAT `accept` rule for guest traffic to `hotspot-walled`, so the redirect does not apply.
2. A forward `accept` rule for guest traffic to `hotspot-walled`. It must sit above the dynamic `hs-unauth` jump and above any static rule that rejects traffic from the guest network to the LAN. Otherwise that reject rule blocks the container.
3. A forward `accept` rule for replies from `hotspot-walled` to the guest network, which the `hs-unauth-to` chain would otherwise drop.

The router resolves the FQDN entries in the list. Guests use the router as their DNS server, so the router and the guests resolve CDN-hosted Google names to the same addresses.

The script also adds a static DNS entry that resolves `wifi.example.com` to the container. Only the guest's browser resolves this name, so it needs no public DNS record. The certificate is still publicly trusted.

The list leaves out `www.google.com` on purpose, because it would also let pending guests use Google search. Add it only if sign-in needs it.

## Verify

On the router:

```
/container/print where hostname="hotspot-auth"
/log/print where message~"hotspot-auth"
/ip/dns/static/print where name="wifi.example.com"
/ip/firewall/address-list/print where list=hotspot-walled
/ip/firewall/filter/print where comment~"hotspot-auth"
/ip/firewall/nat/print where comment~"hotspot-auth"
/user/print detail where name=hotspot-auth
```

- The container is running. The log shows `starting hotspot-auth`, then `requesting certificate via DNS-01`. After a restart it shows `loaded cached certificate`.
- The FQDN rows in `hotspot-walled` have an address.
- The two `hotspot-auth` forward rules are above the dynamic `hs-unauth` jump.
- The `hotspot-auth` user is in the group `hotspot-auth` and has an `address` restriction.

From a LAN host, after the DNS entry exists:

```sh
curl -i https://wifi.example.com/healthz    # 200 and "ok", with a trusted certificate
```

From a phone on the guest network, before you sign in, `https://wifi.example.com/healthz` returns `ok` with no certificate warning, and `https://example.com` does not load.

## Test before you rely on it

Test each item on a real phone on the guest network.

1. Captive-portal browsers. Google can refuse to sign in from an embedded captive-portal browser and return `disallowed_useragent`. The login page tells guests to open Safari or Chrome instead. Test both ways.
2. Walled garden. Before you sign in, check which Google pages fail to load, and add their hosts to `list=hotspot-walled` in `rsc/02-router-hotspot-integration.rsc`. Check that other sites stay blocked.
3. Rule order. In `/ip/firewall/filter/print`, the `hotspot-auth: walled garden` rules must be above the dynamic hotspot `hs-unauth` jump.
4. Login method. Check that the hotspot accepts `/login?username=...&password=...`. If it doesn't, set `LOGIN_METHOD=post`.
5. REST permissions. If the service logs `403` from RouterOS, read the note about the `policy` policy in `rsc/secrets.local.rsc.example`.
6. Pending flow. Sign in with a new Google account. You get a notification and the guest sees the waiting page. Enable the user, tap the button again, and check that the guest is online. Disable the user and check that the guest's next login fails.

## Upgrade

The image is `FROM scratch` and shares no layers with the Debian-based containers, so you can upgrade it while they run.

1. Upload the new tar.
2. Run `rsc/upgrade.rsc`. It stops the container, removes it, and adds it again. The script sets `dns=10.0.20.1` only. To use the same DNS list as `rsc/01-router-hotspot-auth.rsc`, add `8.8.8.8` to it.

The certificate is on the data mount, so it survives. `rsc/upgrade.rsc` hard-codes `dns=10.0.20.1` and the root-dir `/storage/containers/hotspot-auth`. Edit it if your values differ.

## Remove

Run these commands on the router. The first block removes the container. The second block removes the DNS entry, the firewall rules, and the REST user.

```
/container/stop   [find where hostname="hotspot-auth"]
/container/remove [find where hostname="hotspot-auth"]
/interface/bridge/port/remove [find interface=veth-hotspot-auth]
/interface/veth/remove [find name=veth-hotspot-auth]
/container/envs/remove   [find where list=hotspot-auth]
/container/mounts/remove [find where list=hotspot-auth]
```

```
/ip/firewall/filter/remove [find comment~"hotspot-auth: walled"]
/ip/firewall/nat/remove    [find comment~"hotspot-auth: walled"]
/ip/firewall/address-list/remove [find list=hotspot-walled]
/user/remove [find name=hotspot-auth]
/user/group/remove [find name=hotspot-auth]
/ip/dns/static/remove [find name="wifi.example.com"]
```

The data in `/storage/container-data/hotspot-auth/data` stays on the disk. Delete it if you no longer need the certificate.

## Add a provider

`internal/idp` is a generic OIDC client.
To add a provider, register another `idp.NewOIDC(...)` in `cmd/hotspot-auth/main.go` and add a button to `hotspot/login.html` that opens `/start?provider=<name>`.

## Code layout

| Path | Contents |
|---|---|
| `cmd/hotspot-auth` | Entry point. |
| `internal/config` | Environment variables. |
| `internal/idp` | OIDC provider: authorization URL, PKCE, and ID token checks. |
| `internal/um` | RouterOS REST client for User Manager. |
| `internal/notify` | Home Assistant webhook. |
| `internal/certs` | Let's Encrypt certificates through lego. |
| `internal/server` | HTTP handlers and page templates. |
| `hotspot/login.html` | Hotspot login page. |
| `rsc/` | RouterOS setup scripts. |

## Security

- Sign-in uses the authorization-code flow with PKCE. The `state` value is tied to the browser with an `HttpOnly` cookie, and the service checks a nonce in the ID token.
- The service accepts only email addresses that Google marks as verified.
- The REST API user is in a group with the minimum policies and can log in only from the container's address. The service never uses `admin`.
- The hand-off to the hotspot is plain HTTP on an open network, so anyone on that network can read the one-time password. It works only until that guest signs in again, and it logs in only as that guest.
- `MAX_NEW_USERS_PER_HOUR` limits how fast new Google accounts can fill User Manager.
- If the guest network can reach router services, the address restriction on the REST user is what stops a guest from using it. Keep the guest network out of any management interface list.
