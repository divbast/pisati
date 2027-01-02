<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Settings

This page is for an operator. It lists every setting Pisati has, says
where Pisati reads them from, and what it does when one is wrong.

Pisati has two kinds of setting:

- **Settings read at start**, from files and environment variables. To
  change one, change it and start Pisati again. Most of this page is
  about these.
- **Settings kept in the database**, which you change with a command or
  in the admin panel while Pisati runs. They are at
  [the end of this page](#settings-in-the-database).

## Where settings come from

Pisati reads its settings from four places, in this order. A place later
in the list wins over the ones before it.

1. The defaults, which the tables below give.
2. The file `pisati.toml`.
3. Each file in the folder `pisati.toml.d` whose name ends in `.toml`,
   in the order of their names.
4. Environment variables whose names start with `PISATI_`.

The file and the folder are in `/etc/pisati`. If the variable
`CONFIGURATION_DIRECTORY` is set, as systemd sets it for a service, they
are in the folder it names. Neither the file nor the folder has to
exist. The examples in these pages use only environment variables.

**In a file**, a setting such as `server.base_url` is the key `base_url`
in the table `[server]`:

```toml
[server]
base_url = "https://blog.example.org"
trusted_proxies = ["172.30.77.2"]

[smtp]
port = "587"
```

- Every value is text in quotes, numbers too. A setting that takes a
  list is a list of texts in square brackets.
- Tables and keys are written in lower case.
- When two files set the same table, their keys are joined. When two
  places set the same list, the later list replaces the earlier one.
- A file holds at most 1 MiB.

**As a variable**, the same setting is `PISATI_`, then the key in upper
case with `_` in place of the dot: `PISATI_SERVER_BASE_URL`. A list is
written with commas between its items.

## Secrets

Pisati has four secrets: the main key, the setup token, the OpenID
Connect client secret and the mail relay's password. You never give a
secret as the value of a setting. Pisati refuses to start if you do, and
does not show the value.

You give each secret as a file, in one of two ways:

- Set the secret's `_file` setting to the full path of the file:
  `keys.main_key_file`, `setup.token_file`, `oidc.client_secret_file`
  or `smtp.password_file`. Write the path in its shortest form: Pisati
  refuses a path that holds `//`, `.` or `..`, or that ends in `/`.
- Or put a file with a fixed name in the folder that the variable
  `CREDENTIALS_DIRECTORY` names, as systemd does for a service's
  credentials. The names are `pisati-main-key`, `pisati-setup-token`,
  `pisati-oidc-client-secret` and `pisati-smtp-password`. Pisati looks
  there only for a secret whose `_file` setting is not set.

[Keys and secrets](keys-and-secrets.md) says what such a file's mode
must be.

## When a setting is wrong

Every command of Pisati reads the settings first, except
`pisati version`. If anything is wrong, the command does nothing. It
prints one line for each problem, all of them at once, and ends with
status 1. Each line names the setting and says what to do:

```text
pisati: log.level (PISATI_LOG_LEVEL) is set to "loud", which is not one of the values it takes. Set it to debug, info, warn or error. The value comes from the environment variable PISATI_LOG_LEVEL.
```

These are also problems:

- a key in a file that Pisati does not know, or one not written in lower
  case;
- a variable whose name starts with `PISATI_` and that names no setting;
- a file that is not valid TOML. Pisati then uses none of that file's
  settings.

## The settings

Each table gives the key, its variable, what it takes, and its default.
"None" means the setting is empty unless you set it.

### `server`

| Key | Variable | Takes | Default |
|---|---|---|---|
| `server.base_url` | `PISATI_SERVER_BASE_URL` | The address visitors use for the site. | None. **Required.** |
| `server.listen` | `PISATI_SERVER_LISTEN` | `host:port` for the site, or `:port` for every address of the machine. | `:8080` |
| `server.internal_listen` | `PISATI_SERVER_INTERNAL_LISTEN` | `host:port` for the health and metrics pages. By default only programs inside the container can reach them: see [Metrics](logs-and-metrics.md#metrics). | `127.0.0.1:8081` |
| `server.trusted_proxies` | `PISATI_SERVER_TRUSTED_PROXIES` | A list of IP addresses, such as `192.0.2.1`, and ranges, such as `192.0.2.0/24`. | None |
| `server.hsts` | `PISATI_SERVER_HSTS` | `include-subdomains`, `host-only` or `preload`. | `include-subdomains` |

- `server.base_url` has no default, and Pisati does not start without
  it. It is an `https` URL with no path, such as
  `https://blog.example.org`. It may hold a port. An `http` URL is taken
  only on `localhost`, `127.0.0.1` or `[::1]`, for use on one machine.
- [The reverse proxy](reverse-proxy.md) explains
  `server.trusted_proxies` and `server.hsts`.

### `storage`

| Key | Variable | Takes | Default |
|---|---|---|---|
| `storage.state_dir` | `PISATI_STORAGE_STATE_DIR` | The full path of the folder for Pisati's state. | `/var/lib/pisati` |

If this setting is not set and the variable `STATE_DIRECTORY` is, as
systemd sets it for a service, Pisati uses the folder that it names.

### `log`

| Key | Variable | Takes | Default |
|---|---|---|---|
| `log.level` | `PISATI_LOG_LEVEL` | `debug`, `info`, `warn` or `error`. | `info` |
| `log.format` | `PISATI_LOG_FORMAT` | `json` or `text`. | `json` |

See [Logs and metrics](logs-and-metrics.md).

### `telemetry`

| Key | Variable | Takes | Default |
|---|---|---|---|
| `telemetry.otlp_endpoint` | `PISATI_TELEMETRY_OTLP_ENDPOINT` | The URL of an OpenTelemetry collector, which starts with `https://` or `http://`. | None: no traces are sent |
| `telemetry.pprof` | `PISATI_TELEMETRY_PPROF` | `on` or `off`. | `off` |

- `telemetry.otlp_endpoint` is the collector's base address. Pisati adds
  `/v1/traces` to it. Do not add that path yourself.
- Pisati reads none of the `OTEL_…` variables that other programs read.
  Only this setting says where traces go.

See [Logs and metrics](logs-and-metrics.md#traces).

### `keys`

| Key | Variable | Takes | Default |
|---|---|---|---|
| `keys.main_key` | `PISATI_KEYS_MAIN_KEY` | Nothing. Pisati refuses it: see [Secrets](#secrets). | — |
| `keys.main_key_file` | `PISATI_KEYS_MAIN_KEY_FILE` | The full path of the file that holds the main key. | None |

- The main key file holds a key of 32 bytes written in base64: 44
  characters, with one line feed after them or none. Pisati refuses a
  line that ends as Windows editors end it, with a carriage return.
  This command writes such a file:

  ```bash
  openssl rand -base64 32 > main-key
  ```

- With no file and no credential, Pisati makes a main key itself and
  keeps it in the state folder. [Keys and secrets](keys-and-secrets.md)
  says why it is better to give one.

### `setup`

| Key | Variable | Takes | Default |
|---|---|---|---|
| `setup.token` | `PISATI_SETUP_TOKEN` | Nothing. Pisati refuses it: see [Secrets](#secrets). | — |
| `setup.token_file` | `PISATI_SETUP_TOKEN_FILE` | The full path of the file that holds the setup token. | None |

The setup token is at least 32 random bytes written in base64, which
`openssl rand -base64 32` also writes. With a token, Pisati offers the
setup page until the site's first owner has set up how they sign in: see
[Accounts](accounts.md#the-first-owner).

### `oidc`

These settings let people sign in through one OpenID Connect provider.
Set none of them, or set `oidc.issuer`, `oidc.client_id`, `oidc.name`
and the client secret together.

| Key | Variable | Takes | Default |
|---|---|---|---|
| `oidc.issuer` | `PISATI_OIDC_ISSUER` | The provider's issuer URL, exactly as the provider's discovery document writes it. | None: no provider |
| `oidc.client_id` | `PISATI_OIDC_CLIENT_ID` | The client ID the provider gave Pisati. | None |
| `oidc.client_secret` | `PISATI_OIDC_CLIENT_SECRET` | Nothing. Pisati refuses it: see [Secrets](#secrets). | — |
| `oidc.client_secret_file` | `PISATI_OIDC_CLIENT_SECRET_FILE` | The full path of the file that holds the client secret. | None |
| `oidc.scopes` | `PISATI_OIDC_SCOPES` | A list of the scopes Pisati asks the provider for. | `openid,profile` |
| `oidc.name` | `PISATI_OIDC_NAME` | The provider's name as visitors know it, of 1 to 40 characters. | None |
| `oidc.mfa_amr` | `PISATI_OIDC_MFA_AMR` | A list of the `amr` values by which the provider says it asked for a second factor, such as `mfa`. | None |
| `oidc.mfa_acr` | `PISATI_OIDC_MFA_ACR` | A list of the `acr` values by which the provider says it asked for a second factor. | None |

### `smtp`

These settings name the mail relay. Set none of them, or set
`smtp.host`, `smtp.username`, `smtp.sender` and the password together.
[Mail](mail.md) explains them.

| Key | Variable | Takes | Default |
|---|---|---|---|
| `smtp.host` | `PISATI_SMTP_HOST` | The relay's host name or IP address, with no scheme and no port. | None: no mail |
| `smtp.port` | `PISATI_SMTP_PORT` | A port from 1 to 65535. | 465 for `tls`, 587 for `starttls` |
| `smtp.security` | `PISATI_SMTP_SECURITY` | `tls` or `starttls`. | `tls` |
| `smtp.username` | `PISATI_SMTP_USERNAME` | The user name the relay asks for: 1 to 256 characters of printable ASCII. | None |
| `smtp.password` | `PISATI_SMTP_PASSWORD` | Nothing. Pisati refuses it: see [Secrets](#secrets). | — |
| `smtp.password_file` | `PISATI_SMTP_PASSWORD_FILE` | The full path of the file that holds the relay's password. | None |
| `smtp.sender` | `PISATI_SMTP_SENDER` | The address the site's mail comes from. | None |
| `smtp.rate` | `PISATI_SMTP_RATE` | The most messages Pisati sends in a minute, from 1 to 6000. | `60` |
| `smtp.ca_file` | `PISATI_SMTP_CA_FILE` | The full path of a file of PEM certificates that the relay's certificate may chain to, besides the system's. At most 1 MiB, and neither its group nor other users may be able to change it. | None |

### `gopher`

These settings turn the Gopher service on. Set none of them, or all
four. [Gopher](gopher.md) explains them.

| Key | Variable | Takes | Default |
|---|---|---|---|
| `gopher.listen` | `PISATI_GOPHER_LISTEN` | The address and port Pisati listens on for Gopher, such as `:7070`. | None |
| `gopher.host` | `PISATI_GOPHER_HOST` | The host name Gopher readers connect to, in ASCII and lower case, or an IP address. | None |
| `gopher.port` | `PISATI_GOPHER_PORT` | The port Gopher readers connect to. | None |
| `gopher.contact` | `PISATI_GOPHER_CONTACT` | A mail address for questions about the server, in ASCII. Gopher shows it to everyone. | None |

### `auth`

| Key | Variable | Takes | Default |
|---|---|---|---|
| `auth.password_sign_in` | `PISATI_AUTH_PASSWORD_SIGN_IN` | `on`, `off` or `off-passkeys-only`. | `on` |

- `off` leaves passkeys and the OpenID Connect provider. Pisati refuses
  it when no provider is set.
- `off-passkeys-only` leaves passkeys, with or without a provider.
- Both need `server.base_url` to be a domain name and not an IP address,
  because browsers make passkeys only for a domain name.

### `site`

| Key | Variable | Takes | Default |
|---|---|---|---|
| `site.mode` | `PISATI_SITE_MODE` | `multi` or `single`. | `multi` |

- `multi` serves many accounts. Each blog is under its own name:
  `https://blog.example.org/NAME/`.
- `single` serves one account's one blog at the site's top address. It
  has no reader, no Chorus and no sign-up.
- **Choose before you start, and do not change it later.** A change
  moves every page to a new address, and gives every blog a new identity
  on the fediverse.
- Pisati does not start in `single` mode while the database holds more
  than one account or more than one blog.

### `dev`

These three settings are for work on Pisati itself. Do not set them on a
real site. See [Development](../development.md).

| Key | Variable | Takes | Default |
|---|---|---|---|
| `dev.vite_url` | `PISATI_DEV_VITE_URL` | The URL of a Vite dev server on `localhost`, `127.0.0.1` or `[::1]`. | None |
| `dev.vite_cert_file` | `PISATI_DEV_VITE_CERT_FILE` | The full path of the certificate that dev server uses for `https`. | None |
| `dev.vite_key_file` | `PISATI_DEV_VITE_KEY_FILE` | The full path of that certificate's private key. | None |

## Settings in the database

These settings are for the site's admins. They apply at once, also to a
Pisati that is running. An admin changes them in the admin panel, and an
operator with these commands:

```bash
pisati settings show
pisati settings set signup-mode approval
pisati settings add embed-hosts player.example.org
pisati settings remove embed-hosts player.example.org
```

These commands need the site's database and its main key, as
[Keys and secrets](keys-and-secrets.md#commands-need-the-same-key) says.
`add` and `remove` also need `pisati serve` to have started once.

| Name | Takes | Default | What it sets |
|---|---|---|---|
| `signup-mode` | `closed`, `approval` or `open` | `closed` | Who can sign up: see [Accounts](accounts.md#sign-up). |
| `invites` | `admins` or `everyone` | `admins` | Who can make invitations. |
| `blogs-per-account` | A whole number from 1 to 10 | `1` | How many blogs one account can have. |
| `default-visibility` | `public`, `unlisted` or `private` | `unlisted` | Who can read a new blog: anyone, anyone with the link, or only its writer. |
| `site-name` | One line of 1 to 60 characters | `Pisati` | The site's name. |
| `site-description` | One line of at most 200 characters | Empty | The site's description. |
| `reader` | `on` or `off` | `off` | The reader: a page of the site's newest posts. |
| `chorus` | `on` or `off` | `off` | Chorus: the reader as the site's front page. It needs the reader. |
| `members-only` | `on` or `off` | `off` | Only people with an account can read the site. |
| `federation` | `on` or `off` | `off` | Blogs can be followed from the fediverse: see [Federation](federation.md). |
| `federation-mode` | `open` or `allow-list` | `open` | Which servers may connect. |
| `nodeinfo-usage` | `on` or `off` | `off` | Tell other servers how many accounts and posts the site has. |
| `subscriptions` | `on` or `off` | `on` | Readers can subscribe to blogs by email. Each blog's writer must also turn it on for the blog. |
| `api` | `on` or `off` | `on` | Programs can use the API at `/api/v1` with a token. While it is off, no token works there. |
| `apps` | `on` or `off` | `off` | Writers can let a writing app post to a blog. While it is on, Pisati fetches an app's address when a writer is asked to approve the app. While it is off, no app's token works. |
| `embed-hosts` | A list of at most 50 hosts, changed with `add` and `remove` | `open.spotify.com`, `player.vimeo.com`, `w.soundcloud.com`, `www.youtube-nocookie.com` | The hosts whose frames and media posts may embed. |

- `signup-mode`, `invites`, `blogs-per-account`, `reader` and `chorus`
  are used only in `multi` mode.
- `pisati settings show` also shows whether mail and Gopher are on, and
  the site's mode. Those are set at start, as above.
