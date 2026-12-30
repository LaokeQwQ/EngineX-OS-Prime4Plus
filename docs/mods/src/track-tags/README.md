# Track Tags manual

Pictures, installing and the source: <https://github.com/xblain/track-tags>

## The Track Tags window

Open it with the **Track Tags** tile in the Control Center. **Editing**, at the bottom left, picks whose settings you change: this deck's or a stick's own. Changes save at once, and **Undo** takes back the last 20.

- **Show:** which groups show, as tint, stripe or both, and how bright.
- **Pairs:** songs that mix well together.
- **Tags:** the tags of each group, with their colour or icon, and their order.
- **Groups:** up to 6. Each has colours or icons, and its own way of tagging.
- **Look:** tint and stripes, how strong, and how groups share the row.
- **More:** switches, the rekordbox options, and the **Tag converter**, which turns words in your comments into tags.

When you rename or delete a tag, or change how a group is tagged, the deck asks whether to change only the tag or also the comments of your songs.

## Ways to tag

| Way | Looks like |
|---|---|
| Symbols | `#club`, `@club`, `!peak`, also `$ % ^ &` |
| Brackets | `[deep]` or `(deep)` |
| Genre | the song's genre, only read |
| My Tags (BETA) | rekordbox's `/* Deep / Vocal */`, only read |

The symbol is part of the tag: `#club` and `@club` are two tags.

## Tagging a song

Hold the song in the track list to open Track Info, tap **Tags**, tap what fits and tap **Save**. Tags go to the front of the comment, your own notes stay behind them.

You can't tag songs that EngineX imported from rekordbox, streamed songs, or songs on a stick in another deck.

## Searching by tags

Open Engine's search and tap **Tags**. Every tag you tap narrows the list. The number on a tag is how many songs would be left. Tags you just gave a song are found once they are no longer waiting.

## Song pairs

Hold the first song to open Track Info, tap **Tags**, **Pairs**, **New pair** and **Pick from track list**, then open Track Info on the second song and tap **Tags**. Or use **Pairs** in the Track Tags window for songs you just played.

Choose the direction, and if you like how you mix them, how long, and where to leave and start. A pair is saved on the stick and, if you want, in both comments: `#chill, into Copper Sky: Bass swap`. While a song plays, the songs that go after it get a white mark with the number of its deck.

Both songs have to be on the same stick. **Options** has your own words, short forms and more ways to mix. **Options › Detect** finds pairs that are already in your comments.

## Settings on a stick

**Copy these settings to…**, on the Tags page, puts your groups, tags and look on a stick. Its songs then show those colours on any deck with this mod. Songs on other sticks show the deck's own settings.

If a stick was pulled out while it was being saved and its settings file is damaged, the mod uses the save before it. The list under **Editing** says so.

## Sticks with rekordbox (BETA)

Switch on **More › rekordbox options**, then choose for each stick: your tags, the colours from rekordbox, or both. rekordbox's newer library (OneLibrary) isn't read for colours.

## What happens to your library

- The mod never writes Engine's library itself. It hands every change to EngineX's own Track Info save.
- While a stick is in use, EngineX keeps the change in a waiting list on the stick. It is written into the library when you take the stick out and put it back in, or restart the deck. On older EngineX versions a restart may not be enough. Until then rekordbox and Engine DJ on a computer don't see it.
- If the song changed in the meantime, or the mod can't tell exactly which song it is, nothing is saved.
- To show the colours of a stick in another deck, the mod reads that stick's settings over Engine's own link. It announces itself there for about a second (UDP 51337, as "Track Tags"). It never writes to the other deck.

The deck's settings are in `/data/enginex/mods-state/track-tags/`, a stick's in its folder `Track Tags`.
