# Remy

[![Build](https://github.com/kjmancuso/remy/actions/workflows/image.yml/badge.svg?branch=main)](https://github.com/kjmancuso/remy/actions/workflows/image.yml?query=branch%3Amain)
[![Version](https://img.shields.io/github/v/tag/kjmancuso/remy?label=version)](https://github.com/kjmancuso/remy/tags)
[![Go version](https://img.shields.io/github/go-mod/go-version/kjmancuso/remy)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

A recipe manager for a family. Recipes live in boxes: yours, your mother's, the
ones your grandmother left you. Each box says whose recipes it holds. Everyone
with an account can read every box, and you choose who can change yours.

![The recipe library, with a tab for each box](docs/library.png)

## Contents

- [A look around](#a-look-around)
- [Run it](#run-it)
  - [In a container](#in-a-container)
  - [Logs](#logs)
  - [Health checks](#health-checks)
- [Boxes, keepers and members](#boxes-keepers-and-members)
- [The files](#the-files)
  - [Backing up to GitHub](#backing-up-to-github)
- [Sharing and importing](#sharing-and-importing)
- [Develop](#develop)
- [License](#license)

## A look around

The same recipes as a list, in dark mode:

![The recipe library as a list, in dark colors](docs/list.png)

A recipe, with ingredients you can scale and times you can tap to start a timer:

![An apple pie recipe from Grandma Rose's box](docs/recipe.png)

What someone without an account sees when you send them a link to a recipe:

![The shared apple pie recipe, with print and download buttons](docs/shared.png)

The week's meals:

![The meal plan for one week](docs/plan.png)

<p>
  <img src="docs/groceries.png" width="60%" alt="A grocery list grouped by aisle, with pantry staples below">
  <img src="docs/phone.png" width="30%" alt="The apple pie recipe on a phone">
</p>

## Run it

    go build -o remy .
    ./remy

Open http://localhost:8080 and create the first account, using the setup code
that Remy prints when it starts. That account is the admin: its **Admin** page adds
and removes everyone else and sets their passwords. Remy doesn't send email, so
pass the passwords on yourself.

| Flag    | Environment | Default          |                              |
|---------|-------------|------------------|------------------------------|
| `-addr` | `REMY_ADDR` | `localhost:8080` | address to listen on         |
| `-data` | `REMY_DATA` | `data`           | folder that holds everything |
| `-log-level` | `REMY_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |

To use Remy from a phone on your home network, run `./remy -addr :8080` and open
`http://<your computer's address>:8080`. That is plain HTTP, so someone else on
the network could read passwords as they are sent; HTTPS is better even at home.
Before putting Remy on the internet, place it behind a proxy that provides HTTPS,
such as Caddy, and have the proxy send `X-Forwarded-Proto`. "Keep screen on" also needs HTTPS.

Forgotten password: `./remy passwd mom@example.com`

### In a container

Each push to `main` publishes an image for amd64 and arm64:

    docker run -d --name remy -p 127.0.0.1:8080:8080 \
      -e REMY_ADDR=:8080 -e TZ=America/New_York \
      -v remy:/home/nonroot ghcr.io/kjmancuso/remy:latest

`docker logs remy` shows the setup code. This is reachable only from the same
computer, ready for an HTTPS proxy. To open it to your whole network, use
`-p 8080:8080`.

Recipes are kept in the `remy` volume. `REMY_ADDR` is needed because Remy
otherwise listens only inside the container, and `TZ` decides when the meal plan
moves to the next day. To set a forgotten password:

    docker exec -i remy /ko-app/remy passwd mom@example.com

### Logs

Remy logs to standard error: one line per request, plus a line for each sign-in,
account, box, recipe, import and backup event. Lines include email and network
addresses, but never passwords, tokens, keys or searches. Health checks, static
files and photos only appear at the `debug` level.

### Health checks

| Path       | Answers 200 when                              | Use it for         |
|------------|-----------------------------------------------|--------------------|
| `/livez`   | the process is responding                     | liveness           |
| `/healthz` | the data folder can also be read and written  | readiness, uptime  |

Neither needs a sign-in. A failing `/healthz` answers 503 and logs the reason.
In a Kubernetes Deployment:

```yaml
spec:
  replicas: 1            # Remy doesn't support more, except during an update
  selector:
    matchLabels: {app: remy}
  strategy:
    type: RollingUpdate
    rollingUpdate:
      maxSurge: 1        # start the new one first
      maxUnavailable: 0  # and stop the old one once it is ready
  template:
    metadata:
      labels: {app: remy}
    spec:
      affinity:
        podAffinity:     # on the same node as the old one, to share its volume
          requiredDuringSchedulingIgnoredDuringExecution:
            - labelSelector:
                matchLabels: {app: remy}
              topologyKey: kubernetes.io/hostname
      securityContext:
        fsGroup: 65532   # lets Remy write to the volume
      containers:
        - name: remy
          image: ghcr.io/kjmancuso/remy:latest
          env:
            - name: REMY_ADDR
              value: ":8080"
          ports:
            - containerPort: 8080
          livenessProbe:
            httpGet: {path: /livez, port: 8080}
          readinessProbe:
            httpGet: {path: /healthz, port: 8080}
          volumeMounts:
            - name: data
              mountPath: /home/nonroot
      volumes:
        - name: data
          persistentVolumeClaim:
            claimName: remy
```

During an update the old and new Remy both use the data folder for a few seconds.
That is safe, because each locks the folder while it saves a change. Keep
`replicas: 1` all the same: backups, print links and the limit on password guesses
are separate in each process.

A `ReadWriteOnce` volume can only be mounted on one node at a time, so the new pod
has to run on the same node as the old one. The `podAffinity` above sees to that.
A `ReadWriteOncePod` volume can't be shared even there, and needs `type: Recreate`.
So does updating from a version of Remy that doesn't have the lock yet.

## Boxes, keepers and members

- The **keeper** is whose recipes they are. It is only a name, so a grandparent
  can have a box without having an account.
- **Everyone** who signs in can read, cook from, copy and export every box.
- **Members** can also change it. An *editor* changes recipes, and an *owner* also
  manages members and can delete the box. Owners add members on the box's page.
- Removing a person hands boxes only they owned to the admin.
- The half-filled circle at the top right switches between light and dark. Until you
  choose, Remy follows the device. Each browser remembers its own choice.
- **Cards** and **List** above the recipes switch between the two views. Each
  browser remembers its own choice.
- Drag the box tabs to put them in the order you like. Everyone has their own order.
- **Hide** on the Boxes page takes a box out of your tabs, **All recipes**, search and
  the meal plan's recipe menu. Nobody else is affected, and **Show** brings it back.
- To move a recipe, drag its card onto a box's tab, or use **Move** on its page.
  You need to be able to change both boxes. Dragging a recipe you can only read
  copies it instead.
- To hand a recipe over to someone else, drag its card onto their box, or use
  **Give** on its page. It becomes theirs: you can still read it, but not change
  it or take it back. To hand over a whole box, make the other person an owner on
  the box's page, then leave it.
- **Print** on a recipe's page prints just the recipe, at the scale you chose.
  In the Home Screen app on an iPad or iPhone it opens the recipe in Safari first,
  because the app itself can't print. That needs iOS 17 or later.
- Copying a recipe into your own box leaves the original alone and records where
  it came from.

Meal plans, grocery lists, pantry staples, hidden boxes and the order of
the tabs belong to each person.

- Drag a planned meal to another day of the week to move it.
- To shop from one grocery list, choose a person under **Shop together** on the
  Groceries page. Once they join, their items move to your list, and both of you
  can add, check off and clear items. Either of you can end it, and the list stays
  with whoever shared it. You share
  pantry staples too: theirs are added to yours, and they get their earlier ones
  back if the sharing ends. Meal plans stay separate.

## The files

    data/
      accounts.json                 logins and sessions (keep private)
      backup.json                   backup settings and key (keep private)
      kitchen/<user>.json           one person's plan, groceries, pantry, tab order and hidden boxes
      boxes/grandmas-kitchen/
        _box.json                   name, keeper, members
        apple-pie.json              one recipe
        apple-pie.jpg               its photo, plus apple-pie.thumb.jpg
      trash/                        deleted recipes and boxes; empty it by hand
      .lock                         keeps two Remys from saving at once; leave it there

To back up, copy the folder. You can edit or add files while Remy runs, and the
changes appear within a second or so. A new recipe only needs a title; Remy adds
an `id`. A file that isn't valid JSON is skipped and named in the log. Run only
one Remy server per data folder, except briefly during an update on Linux, macOS or
BSD. On Windows, stop the old one first.

### Backing up to GitHub

Remy can commit the boxes to a **private** GitHub repository, once a day if
anything changed. The admin sets this up under **Admin → Backups**: name the
repository, then add the key that Remy shows to the repository's deploy keys, with
write access. Remy needs to reach github.com on ports 22 and 443.

A backup holds recipes, photos and who can change each box. It leaves out
thumbnails, logins, meal plans and groceries. The deploy key is kept in
`backup.json` in the data folder.

To restore, stop Remy, copy `boxes/` from the repository into the data folder, and
start it again. If the accounts are gone too, create them with the same email
addresses, because boxes recognize people by email.

## Sharing and importing

- **Anyone, with a link.** **Share** on a recipe's page can create a public link.
  Whoever has it can read, print and download that one recipe without an account,
  as text, for Paprika or Remy, or as schema.org data. The page leaves out whose recipe it is, its
  rating and categories, and its notes unless you include them. It works until you
  choose **Stop sharing**, or give away or delete the recipe. Only people who can
  change a recipe can create or stop its link, though the admin can see every link,
  and stop any of them, under **Admin → Sharing links**. Pasted into Slack, Discord
  or another chat app that can reach your server, a link shows the recipe's title,
  photo and description, and the app may keep its copy after you stop sharing.
- **From a link.** Shared pages carry [schema.org](https://schema.org/Recipe)
  data, so recipe apps that import from a web address can read them. So can another
  Remy, under **From a web page** on its Import page, which also keeps the headings
  and any notes you included. Remy only fetches from the public internet, so
  between home servers use a code or a file.
- **Another Remy.** The same page gives you a code to paste into a
  message, or a file, which also carries the photo. The other person adds either
  one on their Import page and gets their own copy. The two servers never need to
  reach each other. Recipe files straight from a box folder or a backup work too.
- **Web pages** that publish schema.org recipe data, as most recipe sites do.
  Some sites block automated requests; add those by hand.
- **Paprika** exports (`.paprikarecipes`). Boxes can be exported in the same
  format, which is also how to send a whole box to another Remy.

Links work only for people who can reach your Remy. To let them in from the
internet without opening the rest, have your proxy pass on just these paths:
`/p/`, `/static/` and `/theme`.

## Develop

    go test ./...

GitHub Actions runs the tests, then builds the image with [ko](https://ko.build).
Pushing a tag such as `v1.0.0` publishes an image with that tag.

The account page and the startup log show which version is running: the tag, if
there is one, and the commit. Go records these when it builds from a Git checkout.

## License

[MIT](LICENSE)
