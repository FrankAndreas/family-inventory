# Deploying the inventory on a Synology NAS (or any Docker system)

The app runs as two containers from images on GitHub Container Registry (GHCR):

- **backend** (`ghcr.io/frankandreas/family-inventory/backend`): the API, with the SQLite database and the files in `./data`
- **frontend** (`ghcr.io/frankandreas/family-inventory/frontend`): nginx serving the app on port 8080 inside the
  container, forwarding `/api` to the backend (uploads up to 26 MB; the backend refuses files over 25 MB itself)

Same setup as the other family apps, so all of them run side by side on one NAS (inventory **8089**). Check that 8089 is free on your NAS first
(`sudo docker ps --format '{{.Ports}}'`), or pick another `PORT`.

## Prerequisites

- A Synology NAS with **Container Manager** (Docker) installed.
- SSH access to the NAS (**Control Panel → Terminal & SNMP → Enable SSH**).
- The family hub running on the same NAS (below).
- If the GitHub repository or its packages are **private**, a GitHub token with `read:packages` on the NAS
  (`sudo docker login ghcr.io`).

## Installation

1. **Choose the user the app runs as.** Reuse the DSM user of the other family apps (e.g. `familyapps`) and look up its
   IDs over SSH: `id familyapps` (e.g. `uid=1031(familyapps) gid=100(users)`). Skip this to run as the image's
   built-in user (999:999).
2. **Prepare the folder.** Create `/volume1/docker/inventory`, upload `docker-compose.yml` into it **renamed to
   `compose.yaml`**, and create the data folder, **owned by the app's user** (PUID/PGID): the backend never runs as
   root and cannot write to a folder it doesn't own, so it would not start.
   ```bash
   cd /volume1/docker/inventory
   sudo mkdir -p data
   sudo chown -R 1031:100 data    # the IDs from step 1, or 999:999
   ```
3. **Create `.env`** (see `.env.example` for all settings):
   ```bash
   printf 'PUID=1031\nPGID=100\nPORT=8089\nHUB_URL=http://<NAS_IP>:8086\nHUB_PUBLIC_URL=https://home.local.<domain>\n' | sudo tee .env
   sudo chmod 600 .env
   ```
4. **Start** it:
   ```bash
   sudo docker-compose pull
   sudo docker-compose up -d
   ```
5. **Open** `https://inventar.local.<domain>` once [HTTPS at home](#https-at-home-recommended) is set up: the family
   hub's login cookie only reaches addresses under `local.<domain>`.

### Logging in: the family hub

The inventory has no PINs of its own: the family logs in at the family hub (FrankAndreas/family-hub), which runs on
the same NAS.

1. In the hub's **Einstellungen → Apps**, add a tile for the inventory with the **app key `inventory`** (the backend's
   `HUB_APP_KEY`; it must be exactly the same), its address (`https://inventar.local.<domain>`) and tick everyone who
   may use it. Names, roles (parent, child) and languages all come from the hub.
2. **`HUB_URL`** is how the *backend* reaches the hub, from container to container over the LAN
   (`http://<NAS_IP>:8086`); **`HUB_PUBLIC_URL`** is where the *browser* is sent to log in and out
   (`https://home.local.<domain>`). They are different on purpose: the first never leaves the NAS, the second must
   work in a browser.
3. Parents can do everything; children see what is visible to everyone, add and change their own things. "Log out"
   here logs out in the hub (and so in every family app).

Without `HUB_URL` the backend refuses every login.

### Verbindung zum Budget (connection to the budget)

Optional: parents at home can take things over from the family budget (FrankAndreas/family-budget-dashboard): a booking
line or an investment becomes a thing with its price, purchase date and receipts, and a thing links back to its booking.
Children with a Jugendlohn take over their own bookings too (not the link back, which is for parents).

1. **`BUDGET_URL`** is how the *backend* reaches the budget, over the LAN (`http://<NAS_IP>:8081`); **`BUDGET_PUBLIC_URL`**
   is the budget's address in the *browser* (`https://budget.local.<domain>`), for the link from a thing to its
   booking. As with the hub, the first never leaves the NAS and the second must work in a browser.
2. Both are needed: if either is empty (the default), the connection is off, and no button or link is shown.
3. The budget needs the opposite settings for its inventory button, again both: **`INVENTORY_URL`** and
   **`INVENTORY_PUBLIC_URL`** (see its README_DOCKER.md).
4. The inventory asks the budget with the person's own family login, so the budget decides what that person may see.
   It only does so at home: from outside, prices, receipts and budget links are never shown.

### Where the data is

`data/` holds everything worth keeping: the database `inventory.db`, the uploaded files (`data/files/`) and their
thumbnails (`data/thumbs/`, which can be made again). **Back up the whole folder** (e.g. with Hyper Backup): the
update script's database backup (`db-backups/`) does not include the files, and a database without its files has
photos, manuals and receipts missing. Receipts are private: keep backups where only you can reach them.

### HTTPS at home (recommended)

The DNS record and the `*.local.<domain>` wildcard certificate from family-budget-dashboard (its README_DOCKER.md,
"HTTPS at home") cover this app too. Only the reverse proxy entry is new:

1. **Control Panel → Login Portal → Advanced → Reverse Proxy → Create**: source HTTPS, `inventar.local.<domain>`,
   port 443, **Enable HSTS**; destination HTTP, `localhost`, port 8089.
2. **Control Panel → Security → Certificate → Settings**: pick the `*.local.<domain>` certificate for the new entry.
3. Open `https://inventar.local.<domain>` on the phones and save it to the home screen.

Uploads of up to 26 MB pass the nginx in the frontend container; if an upload of a large photo or PDF fails with
"too large" for a file under 25 MB, check the proxy entry for a size limit.

### From outside: Cloudflare Tunnel and Access (optional)

Away from home the family logs in with Cloudflare Access (an e-mail code); the inventory passes that login on to the
family hub, which knows each person by their **confirmed** e-mail address there. **From outside there are no prices
and no receipts**, whatever the settings say; files of those kinds can only be added at home.

1. **Tunnel route.** **Zero Trust → Networks → Connectors → Cloudflare Tunnels** → the NAS's tunnel → **Published
   application routes → Add**: subdomain `inventar`, your domain, path empty, service `HTTP`, URL `<NAS_IP>:8089`.
2. **Access application.** **Access controls → Applications → Create new application → Public DNS**: subdomain
   `inventar`, your domain, path empty, with the family's policy (the one the other apps use, allowing the family's
   e-mail addresses). Note its **Application Audience (AUD) Tag**.
3. **The hub:** add that AUD tag to `CF_AUDIENCE` in the hub's `.env` (comma-separated, next to the others) and restart
   the hub; give the inventory's tile the outside address `https://inventar.<domain>`, so it shows outside.
4. Everyone who uses it from outside needs a **confirmed** e-mail address in the hub (the one Cloudflare's code is
   sent to). Unknown addresses see "No access".

Never publish step 1 without step 2: the Access application is what keeps strangers out.

"Log out" from outside ends the Cloudflare login (`/cdn-cgi/access/logout`), for every family app at once.

## Automatic updates

`scripts/nas-update.sh` checks for new images and installs them, the same way as in the other family apps:
- it pulls the images
- if there is a new one, it backs up the database to `db-backups/`, keeps the old images as
  `:previous` and restarts the app
- it waits until the backend is healthy, logging to `logs/update.log`

1. Copy `scripts/nas-update.sh` into `/volume1/docker/inventory` and make it executable (or let
   `scripts/deploy-nas.sh` upload it):
   ```bash
   sudo chmod +x /volume1/docker/inventory/nas-update.sh
   sudo /volume1/docker/inventory/nas-update.sh     # should end with "Up to date" or "Update complete"
   ```
2. In **Control Panel → Task Scheduler → Create → Scheduled Task → User-defined script**:
   - user **root**
   - daily, a few minutes apart from the other apps' updates (e.g. 04:10)
   - command `bash /volume1/docker/inventory/nas-update.sh`

If the images are private, log in to the registry once as root:
`sudo docker login ghcr.io -u <github-user>` with a token that has `read:packages`.

To deploy right away from your computer:
```bash
cp .deploy.env.example .deploy.env   # once; then set NAS_HOST and NAS_DIR
scripts/deploy-nas.sh
```

### Rolling back an update

If a new version misbehaves, go back to the previous one. First **disable the scheduled task**, otherwise the next
night installs the same version again. Then, in the app folder:

```bash
cd /volume1/docker/inventory
# 1. Point latest at the previous images (frontend only if it was updated; see logs/update.log)
sudo docker tag ghcr.io/frankandreas/family-inventory/backend:previous ghcr.io/frankandreas/family-inventory/backend:latest
sudo docker tag ghcr.io/frankandreas/family-inventory/frontend:previous ghcr.io/frankandreas/family-inventory/frontend:latest

# 2. Restore the database from the backup taken right before the update
#    (the new version may have changed it). Changes made since the update are lost.
#    The backup is unpacked next to the database and replaces it only if it is whole: after an
#    error from gunzip the database is as it was; take an older backup then. A journal left by a backend that
#    was killed during a write is removed just before: SQLite would apply it to the restored database.
sudo docker stop inventory-backend
sudo sh -c 'gunzip -c db-backups/inventory-YYYYMMDD-HHMMSS.sqlite.gz > data/restored.db &&
    chown --reference=data/inventory.db data/restored.db &&
    rm -f data/inventory.db-journal &&
    mv data/restored.db data/inventory.db'

# 3. Start the previous version
sudo docker-compose up -d backend frontend
```

Re-enable the task once a fixed version is published.

## Trying the Go backend

A drop-in replacement of the backend, written in Go, is published next to the Python one: same API, same database and
files, same settings, a fraction of the memory (measured on a laptop: 9 MiB idle and 20 MiB after uploads, instead of 76
and 120). Trying it means swapping two lines of `compose.yaml`; going back means swapping them back. Nothing is converted:
both versions use the same database and the same files, so what was added under one is there under the other.

1. **Make the new package public** (once; GitHub creates it private): on GitHub, **Packages →
   family-inventory/backend-go → Package settings → Change visibility → Public**. Otherwise the NAS can't pull it (or
   log in to the registry as under [Automatic updates](#automatic-updates)).
2. **Copy the current `nas-update.sh` first, and run it once**, still with Python. The older script can't back up the
   database through the Go backend. From your computer, `scripts/deploy-nas.sh` does both; by hand, copy
   `scripts/nas-update.sh` into `/volume1/docker/inventory` and run
   ```bash
   sudo chmod +x /volume1/docker/inventory/nas-update.sh
   sudo /volume1/docker/inventory/nas-update.sh     # must end with "Up to date" or "Update complete"
   ```
   This also makes sure that the current Python version has opened the database once and brought it to the version the
   Go backend needs (`0002`). Go doesn't update an older database: it refuses to start, and changes nothing.
3. **Swap the two lines** in `/volume1/docker/inventory/compose.yaml`, both in the `backend` service. The image:
   ```yaml
       image: ghcr.io/frankandreas/family-inventory/backend-go:latest
   ```
   and, under `healthcheck`, the test:
   ```yaml
         test: [ "CMD", "inventory", "healthcheck" ]
   ```
   If the list under `environment` doesn't have it yet, add the Go backend's soft memory cap as well (Python ignores
   it, so it can stay when you go back):
   ```yaml
         - GOMEMLIMIT=64MiB
   ```
4. **Install it.** `--force`, because an edited `compose.yaml` alone is no new image to the script. It backs up the
   database first, and changes nothing if that fails:
   ```bash
   sudo /volume1/docker/inventory/nas-update.sh --force     # should end with "Update complete, backend healthy"
   sudo docker ps --filter name=inventory-backend           # the image is now .../backend-go:latest
   ```

From then on the nightly update keeps the Go backend up to date as it did the Python one.

**Going back to Python:** put the two lines back as they were,

```yaml
    image: ghcr.io/frankandreas/family-inventory/backend:latest
```
```yaml
      test: [ "CMD-SHELL", "python3 -c 'import urllib.request; urllib.request.urlopen(\"http://localhost:8000/health\")' || exit 1" ]
```

and run the same command, `sudo /volume1/docker/inventory/nas-update.sh --force`. Keep the database as it is: nothing has
to be restored. This works as well if the Go backend doesn't start: the script then ends with "FAILED: backend not
healthy" after five minutes, and `sudo docker logs inventory-backend` says why.

What you may notice with Go:

- Transparent parts of a picture become white; Python makes them black.
- A photo with damaged camera data is stored; Python fails on it.
- A change in the family hub (a name, a language) may show one page load later: nobody waits for the hub's routine check.

"Rolling back an update" above works the same while Go is in use, with `backend-go` instead of `backend` in the image
names of step 1 (the container is still called `inventory-backend`), but only once an update of the Go backend has been
installed: before that there is no `backend-go:previous`. Until then, go back to Python instead.
