# BY MS BRO 💜.

## Media to Link

Send or forward any **image** or **mp4 video** to the bot and it instantly replies with a `https://graph.org/file/xxxx.jpg` (or `.mp4`) link. Other files (pdf, py, html...) are ignored.

- Telegram bots can download files up to **20 MB** only, so that is the maximum (`MAX_UPLOAD_MB` can lower it).
- Telegraph's own upload endpoint is often disabled (HTTP 400 "Unknown error"). The bot tries telegra.ph, graph.org and te.legra.ph first and then falls back to catbox.moe.
- `MEDIA_BASE_URL` (e.g. `https://te.legra.ph`) forces the domain used for Telegraph file links.

## /Npost - build a post step by step

`/Npost account_number Title` (account number is optional, default 0), then follow the bot:
description (`/skip`) -> images/videos (`/skip`) -> text/link under them -> more media or `/done` -> promo text (`/skip`) -> `/confirm` or `/cancel`.
