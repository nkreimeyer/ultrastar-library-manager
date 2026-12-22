# How to add new songs to your library

This guide is for people who have never done this before. You do not need to know how to use the
command line. Everything is done with the program's browser page, and clicking is enough.

## The idea in one minute

You will get songs from the internet and put them into your song library. Do it in three steps:

1. **Download** the new songs into a separate, empty folder. We call it the **incoming folder**.
2. **Tidy** the incoming folder, so the songs are fixed and the broken ones are found.
3. **Add** the incoming folder to your library. The program sorts the songs into the right place
   and keeps only the best version of a song you already have.

### Words used in this guide

| Word | Meaning |
|---|---|
| **Song** | One folder with a text file (the notes and lyrics), a sound file, and often a video and pictures. |
| **Library** | The folder where all your finished songs live. |
| **Incoming folder** | A new, empty folder where the downloads go first. |
| **Account** | A free sign-up on a website. You need one on USDB and one on ultrastar-es.org. |
| **Dry run / check first** | The program shows what it would do, without changing anything. |

## What a song folder must have, and what it may have

Every song is **one folder**. This is what a good one looks like:

```
ABBA - Dancing Queen/
  ABBA - Dancing Queen.txt        <- the notes and lyrics   (must have)
  ABBA - Dancing Queen.mp3        <- the music              (must have)
  ABBA - Dancing Queen.mp4        <- a video                (may have)
  ABBA - Dancing Queen [CO].jpg   <- a cover picture        (may have)
  ABBA - Dancing Queen [BG].jpg   <- a background picture   (may have)
```

### What it must have

If one of these is missing or wrong, the program calls the song **broken** and sets it aside
instead of adding it to your library.

| Must have | Details |
|---|---|
| **One song text** (`.txt`) | The first line of the file must be a `#TAG:value` line. A text such as `License.txt` is not a song text. |
| **An artist and a title** | The lines `#ARTIST:` and `#TITLE:` in the text. If one is missing and the folder is named `Artist - Title`, the tidy step fills it in for you. |
| **A tempo** | `#BPM:` must be a number above 0 (a decimal comma such as `300,5` is fine). `#GAP:` must also be a number if it is there. |
| **Notes** | At least a few note lines. A song text with no notes at all is broken. An `E` line at the very end is expected, but only a warning if it is missing. |
| **The music** | `#MP3:` (older songs) or `#AUDIO:` (newer songs) must name a sound file that **exists in the folder**, is not empty and really contains audio. Usual types: `.mp3`, `.ogg`, `.flac`, `.m4a`, `.wav`, `.opus`, `.aac`, `.wma`. |
| **Notes that fit the music** | The notes must not run past the end of the sound file, and their timing must go forward (never jump back). Otherwise the lyrics would be sung against the wrong music. |

### What it may have

None of these is required. A missing or faulty one is at most a **warning**, and the song still
goes into your library.

| May have | Details |
|---|---|
| **A video** | Named in `#VIDEO:`. Types such as `.mp4`, `.avi`, `.mkv`, `.webm`, `.mpg`. If the named video is missing, the song works without it. |
| **A cover** | A square-ish picture named in `#COVER:`. Shown in the song list. `.jpg` and `.png` are the safest. |
| **A background** | A picture named in `#BACKGROUND:`, shown behind the lyrics when there is no video. |
| **Separate vocals and instrumental** | `#VOCALS:` and `#INSTRUMENTAL:` files, used by newer karaoke programs. |
| **More information in the text** | `#GENRE:`, `#YEAR:`, `#LANGUAGE:`, `#EDITION:`, `#CREATOR:`, `#VIDEOGAP:`, `#START:`, `#END:`, duet singers (`P1` / `P2`) and so on. |
| **Files the tools leave behind** | A `.usdb` file from the USDB Syncer, and a hidden `.library-manager.json` this program writes. Both are kept. |

### What does not belong in a song folder

Anything else (`.nfo` files, readme files, a second song text, pictures no song text names) counts
as a **leftover file**. The tidy step moves them to a folder called `extra-files`. They are not
deleted.

Also make sure that:

- every song has **its own folder**. Two songs in one folder confuse everything;
- a song text only points to files that are **in the same folder**;
- a folder name with `Artist - Title` helps: it is used to fill in a missing artist or title.

## Before you start

1. Install **library-manager** (the program this repository is about). Download it from the
   [releases page](https://github.com/nkreimeyer/ultrastar-library-manager/releases). Pick the file
   for your computer: Windows `…windows-amd64.exe`, Mac `…darwin-arm64` (newer Macs) or
   `…darwin-amd64` (older Intel Macs), Linux `…linux-amd64`.
2. Optional but useful: install **ffmpeg**. Without it the program still works, but it cannot check
   sounds and videos. Windows users: see [Installing ffmpeg on Windows](ffmpeg-windows.md).
3. Create the incoming folder. Put it **next to** your library, not inside it. For example:

   ```
   Karaoke/
     Library/      <- your finished songs
     Incoming/     <- new, empty. Downloads go here
   ```

## Step 1: Download songs

There are two places to get songs. You can use one or both. Both need a free account.

### Option A: USDB, with the USDB Syncer

**USDB** is a big online database of UltraStar songs. It only stores the notes and lyrics. The
sound, video and pictures come from other sites, for example YouTube. A helper program called
**USDB Syncer** looks up all of that and downloads a complete song for you.

**One-time setup**

1. Create a free account on the USDB website (`usdb.animux.de`, as named in the Syncer's README).
2. Install the Syncer from its [releases page](https://github.com/bohning/usdb_syncer/releases).
   Download the version for your system and start it, like any other program.
   (On Linux, read the "Linux Compatibility" part of the
   [project page](https://github.com/bohning/usdb_syncer) first, because extra packages are needed.)
3. Start the Syncer and sign in with your USDB account.
4. In the Syncer's settings, set the **song folder** to your **Incoming** folder (for example
   `Karaoke/Incoming/USDB`). I could not read the Syncer's settings help, so the exact menu name may
   differ: look for a setting about the song directory or folder.

**Every time you want new songs**

1. Search or browse the song list in the Syncer. Tick the songs you want.
2. Start the download and wait until it says it is finished.
3. Look into your Incoming folder. Every song should now be its own folder.

**If a song does not download completely:** the video or sound comes from another website, and
sometimes it has been removed or blocked in your country. Such a song is incomplete. You can try
again later, or just leave it: step 2 will find it and keep it out of your library.

### Option B: ultrastar-es.org

> **Note:** the website did not let me look at its download pages while I wrote this, so the steps
> here are general. Follow what the site tells you if it differs.

1. Create a free account on [ultrastar-es.org](https://ultrastar-es.org/en) and sign in.
2. Find the songs in the songs section of the site and download them into your Incoming folder
   (for example into `Karaoke/Incoming/UltraStar-ES`).
3. Songs often come as a **compressed file** (ending in `.zip`, `.rar` or `.7z`). Open ("extract")
   each one so that you get a folder with the song inside, then move the compressed file somewhere
   else. **Every song must be its own folder.** Do not put several songs together into one folder.
4. A song folder should hold a text file (`.txt`), a sound file (for example `.mp3`), and ideally a
   video and pictures. If there is no sound file, the song is broken.

> **Be aware:** some songs are protected by copyright, depending on your country. Making sure you
> are allowed to have them is your responsibility.

## Step 2: Tidy the incoming folder

Songs from the internet are often untidy: wrong letters in the lyrics (ä, ö, ü, ñ), wrong file
names, leftover files, and sometimes broken songs. The program fixes most of this for you.

1. Start **library-manager**. On Windows, double-click the `.exe`. Your browser opens a page.
   A black window opens too: **leave it open** while you work. (On a Mac, if it refuses to start
   because the program is from an unknown developer, right-click it and choose "Open".)
2. Click **Tidy up my library**.
3. When it asks for the folder, choose your **Incoming** folder (not your library).
4. On the options page you can leave everything at the suggested setting. The most important
   options are on by default: fixing the lyrics' letters and file names, setting aside broken songs
   and leftover files.
5. Start the check. This is a **check first**: nothing is changed yet. When it finishes you see a
   list of what the program wants to do. Read through it. If something looks wrong, untick it.
6. If you are happy, click **Apply**.

Songs that the program sets aside are moved to a separate folder. They are not deleted. If you
notice that a good song was set aside, use **Put back set-aside songs** on the start page.

> **Careful with audio and video options.** "Even out the volume" keeps a backup of each sound file
> it changes; the page **Free up space from audio backups** shows how much space they use.
> "Convert videos" **replaces** the video and cannot be undone, which is why it is off by default.
> If you are unsure, leave it off.

## Step 3: Add the songs to your library

1. On the start page, click **Add new songs to my library**.
2. Choose your **Library** folder and your **Incoming** folder (or the folders inside it, if you
   made one per website).
3. Start the check. Again **nothing is changed yet**. You get a list with every song and what will
   happen to it:
   - A song your library does not have yet is **moved into the library**, into a folder named after
     its first letter (`A`, `B`, … `0-9`, or `#` for everything else).
   - A song your library **already has** is compared with the library's version. The better one
     stays in the library, the other is set aside.
   - A broken song is set aside, not added.
4. Read the list. If it looks right, click **Apply**.
5. When it is done, the Incoming folder should be (almost) empty. The songs have been **moved**,
   not copied.

> **Heads-up for USDB Syncer users:** because in this step the songs are moved out of the Incoming folder, the
> Syncer may no longer find them there. I could not check how the Syncer tracks its songs. If you
> want to re-download a song later to update it, you may have to download it again.

### Something went wrong? Undo it

On the page where the run finished, there is an **Undo** button. It moves all songs of the last
add run back to where they came from. Do this **before** you do anything else with the library.

## Step 4: Check that it worked

- Start your karaoke program (UltraStar, Melody Mania, …) and let it rescan the library. The new
  songs should appear.
- On the program's start page, **See what is in my library** shows how many songs you have now.
- If you want a list of all songs for a spreadsheet, use **Export the song list (CSV)**. This
  appears when you turn on the advanced mode.

## If something is not clear

| Problem | What to do |
|---|---|
| A new song is missing in the library | Look in **Put back set-aside songs**: it may be listed as broken or as a duplicate, with the reason. |
| Something odd happened during Add | Click **Undo** on the result page, right away. |
| Songs show wrong letters (`Ã¤` instead of `ä`) | Run **Tidy up my library** on that folder with "Convert all song texts to UTF-8" ticked. |
| The program says ffmpeg is missing | Install it (see "Before you start"). Only the sound and video checks need it. |

---

## For advanced users: the command line

The same steps without the browser page. Replace the paths with your own. `-n` means dry run:
nothing is changed, and the plan is written to a report.

```bash
# 2. Tidy the incoming folder (fix texts, clean up, find broken songs)
library-manager -s Karaoke/Incoming -k -n     # preview
library-manager -s Karaoke/Incoming -k        # for real (add -move-broken to set broken songs aside)

# 3. Add to the library
library-manager add -s Karaoke/Incoming/USDB -s Karaoke/Incoming/UltraStar-ES -l Karaoke/Library -n   # preview
library-manager add -s Karaoke/Incoming/USDB -s Karaoke/Incoming/UltraStar-ES -l Karaoke/Library      # for real

# Undo the last add
library-manager add -undo -l Karaoke/Library
```

- With several `-s` folders, put the source you trust more first and add `-priority`: it then facors the first `-s` folders songs in case of a duplicate
- Reports are written to `sanitizer-output/` (tidy) and `organize-output/` (add) next to the folder
  you gave. Change this with `-o`.
- All options are described in the [README](../README.md).
