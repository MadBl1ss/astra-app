// The window's own preferences that the daemon has no use for, kept in the
// window's storage like the theme.

/** The subscription's name after a favourite's: none, grey, or tinted. */
export type TagLook = 'off' | 'mono' | 'color';

/** What sits in the middle of Home: the Earth with a beam, or a glass orb that needs no location. */
export type HomeVisual = 'globe' | 'orb';

const TAGS_KEY = 'strelka.subTags';
const VISUAL_KEY = 'strelka.homeVisual';

function isHomeVisual(value: string | null): value is HomeVisual {
  return value === 'globe' || value === 'orb';
}

function loadTags(): TagLook {
  try {
    const saved = localStorage.getItem(TAGS_KEY);
    if (saved === 'off' || saved === 'mono' || saved === 'color') return saved;
  } catch {
    // Storage may be unavailable; the default is fine.
  }
  return 'mono';
}

function forcedVisualFromQuery(): HomeVisual | null {
  try {
    const forced = new URLSearchParams(location.search).get('visual');
    if (isHomeVisual(forced)) return forced;
  } catch {
    // Non-browser test environment.
  }
  return null;
}

function loadSavedVisual(): HomeVisual {
  try {
    const saved = localStorage.getItem(VISUAL_KEY);
    if (isHomeVisual(saved)) return saved;
  } catch {
    // Storage may be unavailable; the default is fine.
  }
  return 'globe';
}

class Prefs {
  tags = $state<TagLook>(loadTags());
  #forcedVisual = forcedVisualFromQuery();
  homeVisual = $state<HomeVisual>(this.#forcedVisual ?? loadSavedVisual());

  /** True when `?visual=` forced the visual for this load without saving. */
  get forcedVisual(): boolean {
    return this.#forcedVisual !== null;
  }

  setTags(look: TagLook): void {
    this.tags = look;
    try {
      localStorage.setItem(TAGS_KEY, look);
    } catch {
      // Not saved; still applied for this run.
    }
  }

  setHomeVisual(visual: HomeVisual): void {
    this.#forcedVisual = null;
    this.homeVisual = visual;
    try {
      localStorage.setItem(VISUAL_KEY, visual);
    } catch {
      // Not saved; still applied for this run.
    }
  }
}

export const prefs = new Prefs();

/** How many tints the tags take turns with; see --tag-N in tokens.css. */
export const TAG_TONES = 6;
