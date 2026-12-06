// The window's own preferences that the daemon has no use for, kept in the
// window's storage like the theme.

/** The subscription's name after a favourite's: none, grey, or tinted. */
export type TagLook = 'off' | 'mono' | 'color';

const TAGS_KEY = 'strelka.subTags';

function loadTags(): TagLook {
  try {
    const saved = localStorage.getItem(TAGS_KEY);
    if (saved === 'off' || saved === 'mono' || saved === 'color') return saved;
  } catch {
    // Storage may be unavailable; the default is fine.
  }
  return 'mono';
}

class Prefs {
  tags = $state<TagLook>(loadTags());

  setTags(look: TagLook): void {
    this.tags = look;
    try {
      localStorage.setItem(TAGS_KEY, look);
    } catch {
      // Not saved; still applied for this run.
    }
  }
}

export const prefs = new Prefs();

/** How many tints the tags take turns with; see --tag-N in tokens.css. */
export const TAG_TONES = 6;
