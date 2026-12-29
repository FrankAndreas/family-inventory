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

It shows how the NAS's `nas-update.sh` and `compose.yaml` differ from this repository's files, replaces each only after
you confirm, and runs the update. The old compose file stays beside the new one as `compose.yaml.before-<time>`.

**Keep what is special about your installation in the NAS's `.env`** (ports, folders, keys): the script never copies or
shows that file. A change made by hand in `compose.yaml` shows up in the differences as a line with `-` and is gone once
you confirm; answer `N` to keep the file as it is. `--yes` asks nothing and leaves a `compose.yaml` that differs alone;
`--force` restarts the app even without a new version, e.g. after editing `.env`.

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
    chown --reference=data data/restored.db &&
    rm -f data/inventory.db-journal &&
    mv data/restored.db data/inventory.db'

# 3. Start the previous version
sudo docker-compose up -d backend frontend
```

Re-enable the task once a fixed version is published.

`backend:previous` is what ran before the last update that brought a new image. Right after the change to the Go backend
that is not the image these steps expect: see the next section.

## Changing to the Go backend

The backend used to be written in Python; `backend:latest` is now the one in Go. It uses the same database, files and
settings. An installation made with today's `docker-compose.yml` needs nothing from this section.

### Coming from the trial (`backend-go`)

1. In `/volume1/docker/inventory/compose.yaml`, change the `backend` service's image line. Everything else stays, the
   healthcheck too:
   ```yaml
       image: ghcr.io/frankandreas/family-inventory/backend:latest
   ```
2. Install it. Without `--force` the script says "Up to date" and the old name goes on running:
   ```bash
   sudo /volume1/docker/inventory/nas-update.sh --force     # should end with "Update complete, backend healthy"
   sudo docker ps --filter name=inventory-backend           # the image is now .../backend:latest
   ```

`backend-go` is no longer published: an installation that still names it gets no more updates until step 1 is done.

**Going back** before the next update: first disable the scheduled task, until a fixed version is published; it would
install the newest image again. This change leaves no new `:previous`. If there is a `backend:previous`, it is the Python
image from before the trial, so **don't use it** with the steps above. The image that ran before the change is still there
as `backend-go:latest`: put the old image line back and start it without the script, which would fetch the newest image
first. The database stays as it is.

```bash
sudo docker-compose up -d backend && sudo docker-compose restart frontend
```

From the next update on, `backend:previous` is the Go backend before it, and "Rolling back an update" works as written.

### Coming from the Python backend

Do this **before the next update**: disable the scheduled task, and enable it again at the end.

1. In `/volume1/docker/inventory/compose.yaml`, swap the test under the backend's `healthcheck`. The image line stays:
   ```yaml
         test: [ "CMD", "inventory", "healthcheck" ]
   ```
   If the list under `environment` doesn't have it yet, add the soft memory cap:
   ```yaml
         - GOMEMLIMIT=64MiB
   ```
2. Copy the current `scripts/nas-update.sh` into the folder and run it; `scripts/deploy-nas.sh` does both. It backs up the
   database through the Python backend that is still running, then installs the Go one:
   ```bash
   sudo chmod +x /volume1/docker/inventory/nas-update.sh
   sudo /volume1/docker/inventory/nas-update.sh     # should end with "Update complete, backend healthy"
   ```

What happens otherwise:

- **The healthcheck line is still Python's:** the Go backend is installed and the app works, but Docker counts the container
  as unhealthy, because there is no Python in it. The script waits five minutes and ends with "FAILED: backend not healthy
  after 300s", and every night after that with "FAILED: up to date, but the backend is not healthy". Nothing is lost: copy
  the current script (an older one can't back up the Go backend and stops), swap the line, then run
  `nas-update.sh --force`, in this order.
- **The script is older than the Go backend:** it makes its backup with the container's Python. This one update still works if
  the Python backend is running; every later one ends with "FAILED: database backup failed, not updating" and installs
  nothing, also with `--force`. Copy the current script. The oldest one makes no backup at all if the container was removed.
- **The database is older than version `0002`** (Python updated it at its start, so only if the app wasn't updated for
  long): the Go backend doesn't start and changes nothing; `sudo docker logs inventory-backend` says "the database is at
  version "0001", this backend needs 0002". Run the last Python version once (next paragraph): it updates the database.
  Then change to Go as under "From there to Go again" below, with `--force`.

**Going back to Python:** the last Python images keep names of their own. Put both lines in place,

```yaml
    image: ghcr.io/frankandreas/family-inventory/backend:sha-9f96093
```
```yaml
      test: [ "CMD-SHELL", "python3 -c 'import urllib.request; urllib.request.urlopen(\"http://localhost:8000/health\")' || exit 1" ]
```

and run `sudo /volume1/docker/inventory/nas-update.sh --force`. Keep the database as it is, nothing has to be restored. This
is a stopgap: the nightly update goes on updating the frontend, but this backend image never changes and gets no fixes.

Right after the first Go update `backend:previous` is the Python image as well, but "Rolling back an update" alone isn't
enough: without Python's healthcheck line the container counts as unhealthy.

**From there to Go again:** set the image line to `ghcr.io/frankandreas/family-inventory/backend:latest` and the test to
`[ "CMD", "inventory", "healthcheck" ]`, then run `nas-update.sh --force`. Without `--force` the script says "Up to date" and
Python goes on running.

### What is different with Go

- Transparent parts of a picture become white; Python made them black.
- A photo with damaged camera data is stored; Python failed on it.
- A change in the family hub (a name, a language) may show one page load later: nobody waits for the hub's routine check.
