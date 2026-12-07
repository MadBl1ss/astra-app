export type ThemeChoice = 'dark' | 'light';

// The same key index.html reads before the first paint.
const KEY = 'strelka.theme';

function load(): ThemeChoice {
  try {
    if (localStorage.getItem(KEY) === 'light') return 'light';
  } catch {
    // Storage may be unavailable; dark is the default.
  }
  return 'dark';
}

/**
 * The theme is the window's own setting, the daemon knows nothing of it.
 * Fresh installs always start dark; switching to light is strictly manual.
 * `?theme=dark|light` overrides it for one page load without saving.
 */
class Theme {
  choice = $state<ThemeChoice>(load());
  /** What is on screen now; the toast window is told this one. */
  resolved = $state<ThemeChoice>('dark');
  #forced: ThemeChoice | null;

  constructor() {
    const forced = new URLSearchParams(location.search).get('theme');
    this.#forced = forced === 'dark' || forced === 'light' ? forced : null;
    this.#apply();
  }

  set(choice: ThemeChoice): void {
    this.choice = choice;
    this.#forced = null;
    try {
      localStorage.setItem(KEY, choice);
    } catch {
      // Not saved; still applied for this run.
    }
    this.#apply();
  }

  #apply(): void {
    const resolved = this.#forced ?? this.choice;
    this.resolved = resolved;
    document.documentElement.dataset.theme = resolved;
  }
}

export const theme = new Theme();
