// The session terminal: wterm's DOM renderer on the Ghostty VT core
// (libghostty compiled to WASM), vendored under vendor/wterm and resolved by
// the import map in index.html.
import { WTerm } from '@wterm/dom';
import { GhosttyCore } from '@wterm/ghostty';

const FG = '#d9d6e2';
const BG = '#08070b';

// Every terminal gets its own core instance; the compiled WASM module
// (~600 KB) is cached by URL, so only the first load downloads it.
const load = () => GhosttyCore.load({ foregroundColor: FG, backgroundColor: BG });

// mount puts a terminal for one pane into el and replays what the pane has
// printed so far. onData gets the keys typed into it, as a PTY would.
// The grid keeps the pane's Desktop size (cols × rows): the phone scrolls or
// zooms it, and never resizes the pane under Desktop.
// It returns { write, focus, destroy, size }.
export async function mount(el, { replay = '', onData, cols = 80, rows = 24 }) {
  const term = new WTerm(el, {
    core: await load(), onData, cols, rows, autoResize: false, cursorBlink: true, scrollbackLines: 5000,
  });
  await term.init();
  if (replay) term.write(replay);
  return {
    write: data => term.write(data),
    focus: () => term.focus(),
    destroy: () => term.destroy(),
    size: () => ({ cols: term.cols, rows: term.rows }),
  };
}

// Warm the WASM cache while the list is on screen.
export const preload = () => load().catch(() => {});
