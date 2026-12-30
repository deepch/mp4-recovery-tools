[English](README.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [Русский](README.ru.md) · [Português (Brasil)](README.pt-BR.md) · [日本語](README.ja.md) · [Deutsch](README.de.md) · **Français**

# mp4-recovery-tools

[![Go 1.26.0](https://img.shields.io/badge/Go-1.26.0-00ADD8?logo=go&logoColor=white)](go.mod) [![GitHub release](https://img.shields.io/github/v/release/deepch/mp4-recovery-tools)](https://github.com/deepch/mp4-recovery-tools/releases)

Cet outil répare un MP4 endommagé en préservant autant de vidéo et de son lisibles que possible. Le rapport détaille les pertes.

La commande, le service web et l’application de bureau copient les échantillons intacts sans transcodage. Les MP4 progressifs ou fragmentés donnent un MP4 progressif. L’exemple fourni doit conserver 10 échantillons vidéo et 48 échantillons audio.

[AVC · AAC](testdata/seed/minimal.mp4) · [HEVC](testdata/seed/hevc.mp4) · [CLI](doc/guide.md#command-line) · [HTTP](doc/api.md) · [Desktop](doc/guide.md#desktop-window)

![Service local après réparation sur ordinateur](doc/img/service-desktop.png)

![Même réparation sur écran étroit](doc/img/service-narrow.png)

## Démarrage rapide

Utilisez Go 1.26.0 pour compiler la commande et le service local depuis ce dépôt.

[Téléchargements v0.1.2](https://github.com/deepch/mp4-recovery-tools/releases/tag/v0.1.2) · CLI / Desktop · SHA256SUMS

La commande affiche `0.1.0` indépendamment du tag de publication. Conservez l’original et choisissez de nouveaux chemins de sortie. Essayez d’abord le fichier fourni.

```sh
go build -o mp4recover ./cmd/mp4recover
go build -o mp4recover-svc ./cmd/mp4recover-svc
```

Réparez un fichier.

```sh
./mp4recover version
./mp4recover probe testdata/seed/minimal.mp4
./mp4recover repair testdata/seed/minimal.mp4 -o output.mp4 --report report.json
```

Lancez le service sur cet ordinateur et ouvrez-le dans un navigateur.

```sh
MP4RECOVER_ADDR=127.0.0.1:8080 ./mp4recover-svc
```

La page est accessible sur `http://127.0.0.1:8080`.

## Docker / [Compose](doc/compose.yaml)

Ne lancez qu’un serveur à la fois. Docker publie le port uniquement sur l’interface de bouclage. Téléchargez le résultat avant d’arrêter le conteneur temporaire.

```sh
docker build -t mp4recover:local .
docker run --rm -p 127.0.0.1:8080:8080 mp4recover:local
```

```sh
docker compose -f doc/compose.yaml up --build
```

## API

```sh
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/v1/meta
```

[MP4RECOVER_MAX_BYTES · MP4RECOVER_DIR · MP4RECOVER_TTL](doc/guide.md#local-service) · [POST /v1/jobs](doc/api.md#post-v1jobs)

## Dépannage et tests

Le code 2 peut indiquer que la sortie existe déjà. Choisissez un autre nom. Les pistes chiffrées ne sont pas récupérables. Même en cas de succès, vérifiez les échantillons perdus dans le rapport.

```sh
go vet ./...
go test ./...
```

## Documentation

| Page | Contenu |
| --- | --- |
| [Guide](doc/guide.md) | Installation, commande, service, fenêtre de bureau et rapport |
| [Architecture](doc/architecture.md) | Étapes de la réparation |
| [API](doc/api.md) | Routes HTTP des tâches et de l’interface |

Licence [MIT](LICENSE).

[vdk](https://github.com/deepch/vdk) · [mkv_test](https://github.com/deepch/mkv_test)
