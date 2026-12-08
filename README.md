# BY MS BRO 💜.

## Image / Video to Link

Send or forward any **image** or **mp4 video** to the bot and it replies with ONLY the direct link (caption is ignored). Other files (pdf, py, html...) are ignored.

- Images are hosted on [ImgBB](https://imgbb.com). Get a free API key from https://api.imgbb.com and set it as `IMGBB_API_KEY`.
- Videos are sent to ImgBB first. If ImgBB refuses a video, catbox.moe is used as a fallback.
- Optional: `IMGBB_EXPIRATION` (seconds, 60 - 15552000) deletes ImgBB files automatically. Default: never.
- Telegram bots can download files up to **20 MB** only, so that is the maximum (`MAX_UPLOAD_MB` can lower it).
- Posts and articles (`/page`, `/Npost`) are created on Telegraph and use these external links.

## /Npost - build a post step by step

`/Npost account_number Title` (account number is optional, default 0), then follow the bot:
description (`/skip`) -> images (`/skip`) -> text/link under them -> more images or `/done` -> promo text (`/skip`) -> `/confirm` or `/cancel`.
