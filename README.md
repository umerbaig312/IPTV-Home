# 📺 Home TV

A simple, free, ad-free TV app for the family. It uses the free public channel lists from [iptv-org](https://github.com/iptv-org/iptv).

One screen, used everywhere:

| Device | What you get |
|---|---|
| Windows PC | `HomeTV.exe`: double-click and it opens in its own window |
| Android phone **and** Android TV | `HomeTV.apk`: one app for both |
| iPhone | A web app you add to the home screen from Safari |

## Built-in channel lists
**Pakistani · Indian · English.** (English = English-language channels from every country except Pakistan and India.) Each one opens to big category buttons (News, Entertainment, Movies, Sports, Kids, Religious…) plus "Show all".
More lists (News, Sports, Movies, Urdu, Religious, Kids, Music, UK, UAE, Saudi…) can be added with one click from **＋ Add a list**. You can also paste any `.m3u` link there.

## Official YouTube live channels
Geo News, ARY News, Samaa, Dunya, Express, 92 News, BOL, HUM News, GNN, Aaj, 24 News, Dawn, PTV News and more (plus Madani Channel, ARY Qtv, Makkah and Madinah live) are added to the Pakistani list. Aaj Tak, ABP, India TV, Zee, NDTV and others are added to the Indian list. They play through YouTube's own player.
The app finds each channel's live broadcast when you press play: first from the channel's YouTube page, then from YouTube's live search, keeping only the official channel. Edit `YT_PK` / `YT_IN` in `web/index.html` to add more (format `yt:@handle|search words|official channel name`).
(PC and Android only: the iPhone web version can't look up YouTube.)

## 📻 Radio
The home screen has a Radio button: every country (Pakistan, India, UAE, Saudi Arabia, UK and USA first, then A to Z), and inside each country, categories such as News, Religious, Talk, Sports and Music. Stations come from radio-browser.info, a free public directory, and the app hides stations that don't work, the same as for TV.

## Updates
Both the Android app and the PC app update themselves from this repository's GitHub releases. A green "New version is ready" bar appears on the home screen (or press ⟳ Check for update). Every change pushed here is built automatically and gets a higher version number.
On Android, the first update asks once to allow Home TV to install apps. On PC, keep HomeTV.exe somewhere you can write to, like the Desktop or Documents.

## Player buttons
⏮ previous channel · ▶/⏸ play/pause (Space) · ⏹ stop · ⏭ next channel. ▲/▼ on the keyboard or remote also change the channel.

## Only working channels
The app (PC and Android) tests every channel in the background, the way a player would: it opens the stream and downloads the first piece of video. Channels that don't work are hidden, and "Show not working" brings them back. Results are remembered for 6 hours. "🔄 Check again" tests a list again now.
Channels get an **HD** (720p) or **FULL HD** (1080p) badge when the stream offers that quality, and playback starts at the best quality (it drops down by itself if the internet is slow).

To change the built-in lists for everyone, edit `DEFAULT_LISTS` near the top of the script in `web/index.html`, then upload. GitHub rebuilds all the apps automatically.

## How to use it
- Tap a list, then tap a channel. It plays.
- **★ Favourites:** tap the ☆ on a channel (on the TV remote, *hold OK*). Favourites show at the top of the home screen.
- **Continue watching:** the big button on the home screen opens the last channel that played.
- **While watching:** ▲ / ▼ (remote, keyboard, or swipe on a phone) changes the channel. Back returns to the list.
- Some free channels are offline at any time. If one doesn't play, press ▼ for the next one.

## Getting the Android app and the iPhone version (free, using GitHub)
1. Make a GitHub account. Create a new **public** repository (e.g. `home-tv`) and upload this whole folder to it.
2. GitHub builds everything automatically in about 5 minutes (see the **Actions** tab).
3. Download links (these stay the same forever):
   - `https://github.com/<you>/home-tv/releases/latest/download/HomeTV.apk`
   - `https://github.com/<you>/home-tv/releases/latest/download/HomeTV.exe`
4. **iPhone (once):** in the repo, go to **Settings → Pages → Source: GitHub Actions**, then re-run the build.
   Open `https://<you>.github.io/home-tv/` in Safari → Share → **Add to Home Screen**.
   (iPhone can only play channels with `https://` links. A few `http://` channels work only on PC/Android.)

## Installing on Android TV
1. On the TV, install **Downloader** (by AFTVnews) from the Play Store.
2. Open it and type the APK link from step 3 above. Install it, and allow "unknown apps" for Downloader when asked.
3. **Home TV** appears in the TV's app row, with its own banner.

## Installing on an Android phone
Open the APK link in Chrome on the phone → Download → Open → allow "Install unknown apps" → Install.

## Folder guide
- `web/`: the screen (shared by all versions)
- `pc/`: the Windows app (Go). It plays streams through a small built-in relay, so channels that block browsers still work.
- `android/`: the Android phone + TV app (Kotlin, Media3/ExoPlayer player)
- `.github/workflows/build.yml`: the automatic builder
