import { CELL_WORDS, CLUSTER_BIT, NO_RGB, } from "./worker-protocol.js";
const MAX_COLS = 1024;
const MAX_ROWS = 512;
const BLANK = { char: 32, fg: 256, bg: 256, flags: 0, width: 1 };
/**
 * The built-in core running in a Web Worker. Parsing leaves the main thread,
 * so many busy terminals can use more than one CPU core. Reads come from a
 * mirror the worker refreshes after each batch of writes; effects of a write
 * (cells, replies, titles, bells) arrive asynchronously through the update
 * listener instead of before `writeString` returns.
 */
export class WorkerCore {
    static async load(options = {}) {
        const worker = options.worker ??
            new Worker(new URL("./core-worker.js", import.meta.url), {
                type: "module",
            });
        const core = new WorkerCore(worker);
        await new Promise((resolve, reject) => {
            const onMessage = (event) => {
                if (event.data.t === "ready")
                    resolve();
                else if (event.data.t === "error")
                    reject(new Error(event.data.message));
                else
                    return;
                worker.removeEventListener("message", onMessage);
            };
            worker.addEventListener("message", onMessage);
            // A worker that fails to load or throws before replying never posts.
            worker.addEventListener("error", (event) => reject(new Error(event.message || "worker failed to start")), { once: true });
            core.post({ t: "load", wasmUrl: options.wasmUrl });
        });
        worker.addEventListener("message", (event) => {
            if (event.data.t === "update")
                core.apply(event.data);
        });
        return core;
    }
    constructor(worker) {
        this.cols = 0;
        this.rows = 0;
        this.grid = new Uint32Array(0);
        this.gridClusters = new Map();
        this.dirty = new Uint8Array(0);
        this.cursor = { row: 0, col: 0, visible: true };
        this.modes = {
            cursorKeysApp: false,
            bracketedPaste: false,
            usingAltScreen: false,
            mouseTracking: 0,
            mouseSgr: false,
            mouseEncoding: null,
            focusEvents: false,
            synchronizedOutput: false,
            synchronizedOutputGeneration: 0,
            kittyKeyboardFlags: 0,
        };
        this.title = null;
        this.bells = 0;
        this.responses = [];
        this.resources = {};
        this.scrollback = [];
        this.scrollbackDiscarded = 0;
        this.links = new Map();
        this.listener = null;
        this.worker = worker;
    }
    post(message, transfer = []) {
        this.worker.postMessage(message, transfer);
    }
    /** Stops the worker; the core cannot be used afterwards. */
    dispose() {
        this.listener = null;
        this.worker.terminate();
    }
    setUpdateListener(listener) {
        this.listener = listener;
    }
    resizeMirror(cols, rows) {
        if (cols === this.cols && rows === this.rows)
            return;
        this.cols = cols;
        this.rows = rows;
        this.grid = new Uint32Array(cols * rows * CELL_WORDS);
        this.gridClusters.clear();
        this.dirty = new Uint8Array(rows).fill(1);
    }
    apply(update) {
        this.resizeMirror(update.cols, update.rows);
        for (const [index, uri, id] of update.links)
            this.links.set(index, {
                linkUri: uri,
                linkId: id,
                linkKey: id ? `e\0${id}\0${uri}` : `b\0${index}`,
            });
        const rowWords = update.cols * CELL_WORDS;
        for (let i = 0; i < update.dirtyRows.length; i++) {
            const row = update.dirtyRows[i];
            const src = update.cells.subarray(i * rowWords, (i + 1) * rowWords);
            this.grid.set(src, row * rowWords);
            for (let col = 0; col < update.cols; col++) {
                const key = row * update.cols + col;
                const char = src[col * CELL_WORDS];
                if (char & CLUSTER_BIT)
                    this.gridClusters.set(key, update.clusters[char & ~CLUSTER_BIT]);
                else
                    this.gridClusters.delete(key);
            }
            this.dirty[row] = 1;
        }
        const sb = update.scrollback;
        if (sb.reset)
            this.scrollback = [];
        let o = 0;
        for (const len of sb.lineLengths) {
            const cells = sb.cells.slice(o, o + len * CELL_WORDS);
            let clusters = null;
            for (let col = 0; col < len; col++) {
                const char = cells[col * CELL_WORDS];
                if (char & CLUSTER_BIT)
                    (clusters ?? (clusters = new Map())).set(col, update.clusters[char & ~CLUSTER_BIT]);
            }
            this.scrollback.push({ cells, clusters });
            o += len * CELL_WORDS;
        }
        if (this.scrollback.length > sb.count)
            this.scrollback.splice(0, this.scrollback.length - sb.count);
        this.scrollbackDiscarded = sb.discarded;
        this.cursor = update.cursor;
        this.modes = update.modes;
        if (update.title !== null)
            this.title = update.title;
        this.bells += update.bells;
        this.responses.push(...update.responses);
        this.resources = update.resources;
        this.listener?.();
    }
    unpack(cells, o, cluster) {
        const char = cells[o];
        const w1 = cells[o + 1];
        const w2 = cells[o + 2];
        const cell = {
            char: char & CLUSTER_BIT ? (cluster?.codePointAt(0) ?? 32) : char,
            fg: w1 & 0xffff,
            bg: w1 >>> 16,
            flags: w2 & 0xff,
            width: (w2 >>> 8) & 0xff,
        };
        if (cluster !== undefined)
            cell.chars = cluster;
        if (cells[o + 3] !== NO_RGB)
            cell.fgRgb = cells[o + 3];
        if (cells[o + 4] !== NO_RGB)
            cell.bgRgb = cells[o + 4];
        const link = this.links.get(w2 >>> 16);
        if (link)
            Object.assign(cell, link);
        return cell;
    }
    // -- TerminalCore --
    init(cols, rows) {
        this.links.clear();
        this.scrollback = [];
        this.title = null;
        this.responses = [];
        this.bells = 0;
        this.resizeMirror(clamp(cols, MAX_COLS), clamp(rows, MAX_ROWS));
        this.post({ t: "init", cols, rows });
    }
    resize(cols, rows) {
        this.resizeMirror(clamp(cols, MAX_COLS), clamp(rows, MAX_ROWS));
        this.post({ t: "resize", cols, rows });
    }
    /** Lines of history to keep; extra lines are dropped from the oldest end. */
    setScrollbackLines(lines) {
        if (!Number.isInteger(lines) || lines < 0 || lines > 0xffffffff)
            throw new RangeError(`Invalid scrollback line count: ${lines}`);
        this.post({ t: "scrollbackLines", lines });
    }
    /** Host theme defaults for color queries, applied in order with writes. */
    setThemeColors(colors, options) {
        this.post({
            t: "theme",
            colors: { ...colors, palette: [...colors.palette] },
            ...(options?.quiet ? { options: { quiet: true } } : {}),
        });
    }
    writeString(str) {
        this.post({ t: "write", data: str });
    }
    writeRaw(data) {
        // Copy so the caller may reuse its buffer; the copy moves without cloning.
        const copy = data.slice();
        this.post({ t: "write", data: copy }, [copy.buffer]);
    }
    getCell(row, col) {
        if (row >= this.rows || col >= this.cols)
            return BLANK;
        const key = row * this.cols + col;
        return this.unpack(this.grid, key * CELL_WORDS, this.gridClusters.get(key));
    }
    isDirtyRow(row) {
        return this.dirty[row] === 1;
    }
    clearDirty() {
        this.dirty.fill(0);
    }
    getCols() {
        return this.cols;
    }
    getRows() {
        return this.rows;
    }
    getCursor() {
        return this.cursor;
    }
    cursorKeysApp() {
        return this.modes.cursorKeysApp;
    }
    bracketedPaste() {
        return this.modes.bracketedPaste;
    }
    usingAltScreen() {
        return this.modes.usingAltScreen;
    }
    mouseTracking() {
        return this.modes.mouseTracking;
    }
    mouseSgr() {
        return this.modes.mouseSgr;
    }
    mouseEncoding() {
        return this.modes.mouseEncoding;
    }
    focusEvents() {
        return this.modes.focusEvents;
    }
    synchronizedOutput() {
        return this.modes.synchronizedOutput;
    }
    synchronizedOutputGeneration() {
        return this.modes.synchronizedOutputGeneration;
    }
    kittyKeyboardFlags() {
        return this.modes.kittyKeyboardFlags;
    }
    getTitle() {
        const title = this.title;
        this.title = null;
        return title;
    }
    getBellCount() {
        const bells = this.bells;
        this.bells = 0;
        return bells;
    }
    getResponse() {
        return this.responses.shift() ?? null;
    }
    getResourceState() {
        return this.resources;
    }
    getScrollbackCount() {
        return this.scrollback.length;
    }
    getScrollbackDiscardedCount() {
        return this.scrollbackDiscarded;
    }
    getScrollbackCell(offset, col) {
        const line = this.scrollback[this.scrollback.length - 1 - offset];
        if (!line || col * CELL_WORDS >= line.cells.length)
            return BLANK;
        return this.unpack(line.cells, col * CELL_WORDS, line.clusters?.get(col));
    }
    getScrollbackLineLen(offset) {
        const line = this.scrollback[this.scrollback.length - 1 - offset];
        return line ? line.cells.length / CELL_WORDS : 0;
    }
    /** Unsupported off the main thread; debug tooling sees no entries. */
    getUnhandledSequences() {
        return [];
    }
}
function clamp(value, max) {
    return Math.max(1, Math.min(max, Math.floor(value) || 1));
}
//# sourceMappingURL=worker-core.js.map