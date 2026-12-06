## [Telegraph Go Bot](https://t.me/StarkTelegraphBot)

> A star ⭐ from you means a lot to me !

#### Telegram bot to do anything related to Telegraph. Written in Golang.

[![Open Source Love svg1](https://badges.frapsoft.com/os/v1/open-source.svg?v=103)](https://github.com/ellerbrock/open-source-badges/)

## Usage Guide

A detailed usage guide can be found here : [Telegraph Page](https://telegra.ph/Telegraph-Bot-Usage-Guide-Stark-Bots-02-26)

## Features

## Deployment

### Deploy to Heroku

[![Deploy](https://www.herokucdn.com/deploy/button.svg)](https://heroku.com/deploy)

1. Tap on above button and fill `TOKEN`.
2. Then tap "Deploy App" below it. Wait till deploying is complete (will take atmost 2 minutes).
3. After deploying is complete, tap on "Manage App"
4. Check the logs to see if your bot is ready!

### Deploy to Render (Web Service)

1. Create a **PostgreSQL** instance and copy its *Internal Database URL*.
2. Create a **Web Service** from this repo (Runtime: Go).
   - Build Command: `go build -o bot .`
   - Start Command: `./bot`
3. Add environment variables: `TOKEN`, `DATABASE_URL` (and optionally `OWNER_ID`, `LOG_CHAT`, `MUST_JOIN`).
4. Deploy. The bot opens an HTTP server on Render's `PORT` (so "No open ports detected" is gone) and pings its own `RENDER_EXTERNAL_URL` every 10 minutes so the free instance doesn't fall asleep.

> Only keep **one** running instance per bot token, otherwise Telegram returns `409 Conflict`.

> No `API_ID` / `API_HASH` needed. The bot uses the Telegram Bot API and only needs `TOKEN`.

### Local Deploying

1. Clone the repo

   ```markdown
   git clone https://github.com/StarkBotsIndustries/Telegraph-Go-Bot
   ```

2. Rename `.env.sample` to `.env` and fill values

3. Enter the directory

   ```markdown
   cd Telegraph-Go-Bot
   ```

4. Run all the files in the folder

   ```markdown
   go run .
   ```

## Environment Variables

#### Mandatory Vars

- `TOKEN` - Get this from [@BotFather](https://t.me/BotFather)
- `DATABASE_URL` - Postgres Database URL. If you are deploying on Heroku, they will automatically provide it.

#### Non-Mandatory Vars

- `PORT` - Port of the built-in web server. Render/Heroku set it automatically. Defaults to `8080` locally.
- `KEEP_ALIVE_URL` - Public URL to self-ping every 10 minutes (falls back to `RENDER_EXTERNAL_URL` / `APP_URL`).
- `OWNER_ID` - Your Telegram ID [Recommended To Set]
- `LOG_CHAT` - Log errors to a Telegram Group. Must be a Chat ID of format `-10012345678`.
- `MUST_JOIN` - Telegram Chat where users must join to use the bot. Must be a Chat ID of format `-10012345678`.

## Credits

- [Paul Larsen](https://github.com/PaulSonOfLars) for his [gotgbot](https://github.com/PaulSonOfLars/gotgbot) Library
- [I wanna thank me](https://www.google.com/search?q=i+wanna+thank+me), for my [Telegraph Library](https://github.com/StarkBotsIndustries/telegraph)

[![PRs Welcome](https://img.shields.io/badge/PRs-welcome-brightgreen.svg?style=flat-square)](http://makeapullrequest.com)

## Support

Channel :- [@StarkBots](https://t.me/StarkBots)

Group Chat :- [@StarkBotsChat](https://t.me/StarkBotsChat)

## :)

[![ForTheBadge made-with-go](http://ForTheBadge.com/images/badges/made-with-go.svg)](https://go.dev/)

[![ForTheBadge built-with-love](http://ForTheBadge.com/images/badges/built-with-love.svg)](https://github.com/StarkBotsIndustries)

[![ForTheBadge makes-people-smile](http://ForTheBadge.com/images/badges/makes-people-smile.svg)](https://github.com/StarkBotsIndustries)
