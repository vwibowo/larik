import { loadGhosttyWasm, parseCell, writeString as wasmWriteString, writeBytes as wasmWriteBytes, allocBuffer, freeBuffer, CELL_BYTES, CELL_BYTES_V2, GRAPHICS_IMAGE_BYTES, GRAPHICS_PLACEMENT_BYTES, readGraphicsImages, readGraphicsPlacements, } from "./wasm-bindings.js";
const DEFAULT_COLOR = 256;
const GRAPHEME_BUFFER_BYTES = 256;
const HYPERLINK_BUFFER_BYTES = 1024;
const DEFAULT_FOREGROUND = "#d4d4d4";
const DEFAULT_BACKGROUND = "#1e1e1e";
const SHELL_PHASES = [
    "unknown",
    "prompt",
    "input",
    "running",
    "complete",
];
/** Maximum decoded bytes accepted for one direct Kitty image. */
export const MAX_IMAGE_BYTES = 32 * 1024 * 1024;
const DEFAULT_IMAGE_STORAGE_LIMIT = MAX_IMAGE_BYTES;
const MAX_WASM_U32 = 0xffffffff;
const WTERM_FLAG_BOLD = 0x01;
const WTERM_FLAG_DIM = 0x02;
const WTERM_FLAG_ITALIC = 0x04;
const WTERM_FLAG_UNDERLINE = 0x08;
const WTERM_FLAG_BLINK = 0x10;
const WTERM_FLAG_REVERSE = 0x20;
const WTERM_FLAG_INVISIBLE = 0x40;
const WTERM_FLAG_STRIKETHROUGH = 0x80;
// Our WASM layer packs flags in the same order as wterm (see wasm_api.zig):
//   bold=1, faint=2, italic=4, underline=8, blink=16, inverse=32,
//   invisible=64, strikethrough=128
// This matches wterm's layout exactly, so no remapping is needed.
const _FLAG_SANITY_CHECK = [
    WTERM_FLAG_BOLD,
    WTERM_FLAG_DIM,
    WTERM_FLAG_ITALIC,
    WTERM_FLAG_UNDERLINE,
    WTERM_FLAG_BLINK,
    WTERM_FLAG_REVERSE,
    WTERM_FLAG_INVISIBLE,
    WTERM_FLAG_STRIKETHROUGH,
];
void _FLAG_SANITY_CHECK;
function packRgb(r, g, b) {
    return (r << 16) | (g << 8) | b;
}
const BLANK_CELL = {
    char: 32,
    fg: DEFAULT_COLOR,
    bg: DEFAULT_COLOR,
    flags: 0,
    width: 1,
};
const DEFAULT_SCROLLBACK_LINES = 1000;
function assertScrollbackLines(lines) {
    if (!Number.isInteger(lines) || lines < 0 || lines > 0xffffffff)
        throw new RangeError(`Invalid scrollback line count: ${lines}`);
}
function parseColor(value, option) {
    if (!/^#[0-9a-f]{6}$/i.test(value)) {
        throw new Error(`@wterm/ghostty: ${option} must be a #RRGGBB color`);
    }
    return Number.parseInt(value.slice(1), 16);
}
function imageStorageLimit(options) {
    const value = options.imageStorageLimit ?? DEFAULT_IMAGE_STORAGE_LIMIT;
    if (!Number.isSafeInteger(value) || value < 0 || value > MAX_WASM_U32) {
        throw new Error("@wterm/ghostty: imageStorageLimit must be an integer between 0 and 4294967295");
    }
    return value;
}
function cloneGraphicsState(state) {
    return {
        generation: state.generation,
        images: state.images.map((image) => ({ ...image })),
        placements: state.placements.map((placement) => ({ ...placement })),
    };
}
/**
 * Terminal core powered by libghostty built from source. Implements the
 * same `TerminalCore` interface as wterm's built-in Zig core, providing
 * full-featured VT emulation including proper Unicode grapheme handling,
 * all SGR attributes, terminal modes, and more.
 *
 * @example
 * ```ts
 * import { WTerm } from '@wterm/dom';
 * import { GhosttyCore } from '@wterm/ghostty';
 *
 * const core = await GhosttyCore.load();
 * const term = new WTerm(el, { core });
 * await term.init();
 * ```
 */
export class GhosttyCore {
    constructor(wasm, options) {
        this.termPtr = 0;
        this._themeColors = null;
        this._viewportBufPtr = 0;
        this._viewportBufSize = 0;
        this._viewportView = null;
        this._viewportStale = true;
        this._cols = 0;
        this._rows = 0;
        // One decoded scrollback row, reused across the per-column reads the
        // renderer does for that row.
        this._scrollbackBufPtr = 0;
        this._scrollbackBufSize = 0;
        this._scrollbackView = null;
        this._scrollbackOffset = -1;
        this._scrollbackLen = 0;
        this._graphemeBufPtr = 0;
        this._graphemeBufSize = GRAPHEME_BUFFER_BYTES;
        this._hyperlinkBufPtr = 0;
        this._hyperlinkBufSize = HYPERLINK_BUFFER_BYTES;
        this._graphicsBufPtr = 0;
        this._graphicsBufSize = 0;
        this._graphicsState = null;
        this._disposed = false;
        this._positionOwner = {};
        this.wasm = wasm;
        this._cellBytes =
            wasm.exports.get_viewport_v2 && wasm.exports.get_scrollback_line_v2
                ? CELL_BYTES_V2
                : CELL_BYTES;
        this._options = options;
        this._foregroundRgb = parseColor(options.foregroundColor ?? DEFAULT_FOREGROUND, "foregroundColor");
        this._backgroundRgb = parseColor(options.backgroundColor ?? DEFAULT_BACKGROUND, "backgroundColor");
        if (options.scrollbackLines !== undefined) {
            assertScrollbackLines(options.scrollbackLines);
            if (!wasm.exports.set_scrollback_lines)
                throw new Error("This WASM build cannot set scrollback in lines");
        }
        this._scrollbackLines =
            options.scrollbackLines ??
                (options.scrollbackLimit === undefined &&
                    wasm.exports.set_scrollback_lines
                    ? DEFAULT_SCROLLBACK_LINES
                    : null);
    }
    /**
     * Load the ghostty-vt WASM binary and create a new `GhosttyCore`.
     * The returned core is ready to be passed as the `core` option to `WTerm`.
     */
    static async load(options = {}) {
        const wasm = await loadGhosttyWasm(options.wasmPath);
        return new GhosttyCore(wasm, options);
    }
    // -- Lifecycle --
    init(cols, rows) {
        if (this._disposed)
            return;
        if (this.termPtr !== 0)
            this._deinitTerminal();
        this._cols = cols;
        this._rows = rows;
        const scrollback = this._options.scrollbackLimit ?? 10000;
        this.termPtr = this.wasm.exports.init(cols, rows, scrollback, this._foregroundRgb, this._backgroundRgb, imageStorageLimit(this._options));
        if (this.termPtr === 0)
            return;
        if (this._scrollbackLines !== null)
            this.wasm.exports.set_scrollback_lines?.(this.termPtr, this._scrollbackLines);
        if (this._themeColors)
            this.setThemeColors(this._themeColors);
        if (this._graphemeBufPtr !== 0)
            freeBuffer(this.wasm, this._graphemeBufPtr, this._graphemeBufSize);
        this._graphemeBufPtr = allocBuffer(this.wasm, GRAPHEME_BUFFER_BYTES);
        if (this._hyperlinkBufPtr !== 0) {
            freeBuffer(this.wasm, this._hyperlinkBufPtr, this._hyperlinkBufSize);
        }
        this._hyperlinkBufSize = HYPERLINK_BUFFER_BYTES;
        this._hyperlinkBufPtr = allocBuffer(this.wasm, HYPERLINK_BUFFER_BYTES);
        this._allocViewportBuffer();
        this._invalidate();
    }
    resize(cols, rows) {
        if (this._disposed || this.termPtr === 0)
            return;
        this._cols = cols;
        this._rows = rows;
        this.wasm.exports.resize(this.termPtr, cols, rows);
        this._allocViewportBuffer();
        this._invalidate();
    }
    // -- I/O --
    getColorOverrides() {
        const read = this.wasm.exports.get_color_override;
        const colors = {};
        if (this._disposed || this.termPtr === 0 || !read)
            return colors;
        for (const [index, key] of ["foreground", "background", "cursor"].entries()) {
            const value = read(this.termPtr, index);
            if (value >= 0)
                colors[key] = value;
        }
        return colors;
    }
    writeString(str, afterChunk) {
        if (this._disposed || this.termPtr === 0)
            return;
        wasmWriteString(this.wasm, this.termPtr, str, afterChunk);
        this._invalidate();
    }
    writeRaw(data, afterChunk) {
        if (this._disposed || this.termPtr === 0)
            return;
        wasmWriteBytes(this.wasm, this.termPtr, data, afterChunk);
        this._invalidate();
    }
    // -- Grid --
    trackPosition(position) {
        const { track_position, resolve_position, release_position } = this.wasm.exports;
        if (this._disposed ||
            !this.termPtr ||
            !track_position ||
            !resolve_position ||
            !release_position ||
            !Number.isInteger(position.row) ||
            position.row < 0 ||
            position.row > MAX_WASM_U32 ||
            !Number.isInteger(position.col) ||
            position.col < 0 ||
            position.col >= 65536)
            return null;
        const ptr = this.termPtr;
        const owner = this._positionOwner;
        const handle = track_position(ptr, position.row, position.col);
        if (!handle)
            return null;
        let disposed = false;
        const tracked = {
            resolve: () => {
                if (disposed || owner !== this._positionOwner)
                    return null;
                const value = resolve_position(ptr, handle);
                if (value < 0)
                    return null;
                return { row: Math.floor(value / 65536), col: value % 65536 };
            },
            dispose: () => {
                if (disposed)
                    return;
                disposed = true;
                if (owner === this._positionOwner)
                    release_position(ptr, handle);
            },
        };
        return tracked;
    }
    getRowMetadata(row) {
        return this._readRowMetadata(this.wasm.exports.get_row_wraps, row);
    }
    getCell(row, col) {
        if (this._disposed || this.termPtr === 0)
            return BLANK_CELL;
        this._ensureViewport();
        const view = this._viewportView;
        if (!view)
            return BLANK_CELL;
        const idx = row * this._cols + col;
        const byteOffset = idx * this._cellBytes;
        if (byteOffset + this._cellBytes > this._viewportBufSize)
            return BLANK_CELL;
        const cell = parseCell(view, byteOffset, this._cellBytes);
        // A continuation cell carries no content of its own, so the blank test
        // matches it. Returning BLANK_CELL would hide the width the renderer
        // needs to skip it.
        if (cell.codepoint === 0 &&
            cell.flags === 0 &&
            cell.colorFlags === 0 &&
            !cell.hasHyperlink &&
            !cell.spacerHead &&
            cell.width !== 0)
            return BLANK_CELL;
        const result = {
            char: cell.codepoint || 32,
            fg: DEFAULT_COLOR,
            bg: DEFAULT_COLOR,
            flags: cell.flags,
            width: cell.width,
        };
        if (cell.underlineStyle !== undefined)
            result.underlineStyle = cell.underlineStyle;
        if (cell.underlineRgb !== undefined)
            result.underlineRgb = cell.underlineRgb;
        if (cell.hasGrapheme)
            result.chars = this._readGrapheme(row, col);
        if (cell.spacerHead)
            result.spacerHead = true;
        if (cell.hasHyperlink)
            Object.assign(result, this._readHyperlink(row, col, false));
        if (cell.colorFlags & 1)
            result.fgRgb = packRgb(cell.fgR, cell.fgG, cell.fgB);
        if (cell.colorFlags & 2)
            result.bgRgb = packRgb(cell.bgR, cell.bgG, cell.bgB);
        return result;
    }
    isDirtyRow(row) {
        if (this._disposed || this.termPtr === 0)
            return false;
        this._ensureViewport();
        return this.wasm.exports.is_dirty_row(this.termPtr, row) !== 0;
    }
    clearDirty() {
        if (this._disposed || this.termPtr === 0)
            return;
        this.wasm.exports.clear_dirty(this.termPtr);
        this._viewportStale = true;
    }
    getCols() {
        return this._cols;
    }
    getRows() {
        return this._rows;
    }
    // -- Cursor --
    getCursor() {
        if (this._disposed || this.termPtr === 0) {
            return { row: 0, col: 0, visible: false };
        }
        this._ensureViewport();
        const shape = this.wasm.exports.get_cursor_shape?.(this.termPtr) ?? 0;
        return {
            row: this.wasm.exports.get_cursor_row(this.termPtr),
            col: this.wasm.exports.get_cursor_col(this.termPtr),
            visible: this.wasm.exports.get_cursor_visible(this.termPtr) !== 0,
            shape: shape === 1 ? "underline" : shape === 2 ? "bar" : "block",
            blinking: (this.wasm.exports.get_cursor_blinking?.(this.termPtr) ?? 0) !== 0,
        };
    }
    // -- Modes --
    cursorKeysApp() {
        if (this._disposed || this.termPtr === 0)
            return false;
        return this.wasm.exports.cursor_keys_app(this.termPtr) !== 0;
    }
    bracketedPaste() {
        if (this._disposed || this.termPtr === 0)
            return false;
        return this.wasm.exports.bracketed_paste(this.termPtr) !== 0;
    }
    usingAltScreen() {
        if (this._disposed || this.termPtr === 0)
            return false;
        return this.wasm.exports.using_alt_screen(this.termPtr) !== 0;
    }
    mouseTracking() {
        if (this._disposed || this.termPtr === 0)
            return 0;
        const mode = this.wasm.exports.mouse_tracking(this.termPtr);
        return mode === 1000 || mode === 1002 || mode === 1003 ? mode : 0;
    }
    mouseSgr() {
        if (this._disposed || this.termPtr === 0)
            return false;
        return this.wasm.exports.mouse_sgr(this.termPtr) !== 0;
    }
    mouseEncoding() {
        if (this._disposed || this.termPtr === 0)
            return null;
        const mode = this.wasm.exports.mouse_encoding?.(this.termPtr);
        if (mode === undefined)
            return this.mouseSgr() ? "sgr" : null;
        switch (mode) {
            case 0:
                return "x10";
            case 1:
                return "utf8";
            case 2:
                return "sgr";
            case 3:
                return "urxvt";
            case 4:
                return "sgr-pixels";
            default:
                return null;
        }
    }
    focusEvents() {
        if (this._disposed || this.termPtr === 0)
            return false;
        return this.wasm.exports.focus_events(this.termPtr) !== 0;
    }
    synchronizedOutput() {
        if (this._disposed || this.termPtr === 0)
            return false;
        return this.wasm.exports.synchronized_output(this.termPtr) !== 0;
    }
    synchronizedOutputGeneration() {
        if (this._disposed || this.termPtr === 0)
            return 0;
        return this.wasm.exports.synchronized_output_generation(this.termPtr);
    }
    modifyOtherKeys() {
        if (this._disposed || this.termPtr === 0)
            return 0;
        return this.wasm.exports.modify_other_keys?.(this.termPtr) === 2 ? 2 : 0;
    }
    kittyKeyboardFlags() {
        if (this._disposed || this.termPtr === 0)
            return 0;
        return this.wasm.exports.kitty_keyboard_flags?.(this.termPtr) ?? 0;
    }
    getGraphicsState() {
        if (this._disposed || this.termPtr === 0)
            return null;
        const generation = this.wasm.exports.graphics_generation?.(this.termPtr);
        const imageCount = this.wasm.exports.graphics_image_count?.(this.termPtr) ?? 0;
        const placementCount = this.wasm.exports.graphics_placement_count?.(this.termPtr) ?? 0;
        if (generation === undefined || !Number.isSafeInteger(generation))
            return null;
        if (!Number.isSafeInteger(imageCount) ||
            !Number.isSafeInteger(placementCount) ||
            imageCount < 0 ||
            placementCount < 0)
            return null;
        // The WASM record exports are intentionally bounded. Do not expose a
        // silently truncated snapshot when a malformed or unexpectedly large
        // backend reports more records than the adapter can copy.
        if (imageCount > 16384 || placementCount > 16384)
            return null;
        const imageCapacity = imageCount;
        const placementCapacity = placementCount;
        if (!Number.isSafeInteger(imageCapacity) ||
            !Number.isSafeInteger(placementCapacity))
            return null;
        const size = imageCapacity * GRAPHICS_IMAGE_BYTES +
            placementCapacity * GRAPHICS_PLACEMENT_BYTES;
        if (!Number.isSafeInteger(size))
            return null;
        if (size === 0) {
            if (this._graphicsBufPtr !== 0)
                freeBuffer(this.wasm, this._graphicsBufPtr, this._graphicsBufSize);
            this._graphicsBufPtr = 0;
            this._graphicsBufSize = 0;
            const result = {
                generation,
                images: [],
                placements: [],
            };
            this._graphicsState = result;
            return cloneGraphicsState(result);
        }
        if (size !== this._graphicsBufSize || this._graphicsBufPtr === 0) {
            if (this._graphicsBufPtr !== 0)
                freeBuffer(this.wasm, this._graphicsBufPtr, this._graphicsBufSize);
            this._graphicsBufSize = size;
            this._graphicsBufPtr = allocBuffer(this.wasm, size);
        }
        if (this._graphicsBufPtr === 0)
            return null;
        try {
            const images = readGraphicsImages(this.wasm, this.termPtr, this._graphicsBufPtr, imageCapacity);
            const placements = readGraphicsPlacements(this.wasm, this.termPtr, this._graphicsBufPtr + imageCapacity * GRAPHICS_IMAGE_BYTES, placementCapacity);
            const result = {
                generation,
                images: images.map((image) => ({ ...image })),
                placements: placements.map((placement) => ({ ...placement })),
            };
            this._graphicsState = result;
            return cloneGraphicsState(result);
        }
        catch {
            return null;
        }
    }
    getGraphicsImage(imageId, version) {
        if (this._disposed || this.termPtr === 0)
            return null;
        const state = this._graphicsState ?? this.getGraphicsState();
        const image = state?.images.find((value) => value.imageId === imageId && value.version === version);
        if (!image ||
            !this.wasm.exports.graphics_image_size ||
            !this.wasm.exports.graphics_image_copy)
            return null;
        let size;
        try {
            size = this.wasm.exports.graphics_image_size(this.termPtr, imageId, version);
        }
        catch {
            return null;
        }
        const expectedSize = image.width * image.height * 4;
        if (!Number.isSafeInteger(size) ||
            size <= 0 ||
            !Number.isSafeInteger(expectedSize) ||
            size !== expectedSize)
            return null;
        const ptr = allocBuffer(this.wasm, size);
        if (ptr === 0)
            return null;
        try {
            const copied = this.wasm.exports.graphics_image_copy(this.termPtr, imageId, version, ptr, size);
            if (copied !== size)
                return null;
            const rgba = new Uint8Array(this.wasm.exports.memory.buffer, ptr, copied).slice();
            return {
                imageId,
                version,
                width: image.width,
                height: image.height,
                rgba,
            };
        }
        catch {
            return null;
        }
        finally {
            freeBuffer(this.wasm, ptr, size);
        }
    }
    getResourceState() {
        const limit = imageStorageLimit(this._options);
        if (this._disposed ||
            !this.termPtr ||
            !this.wasm.exports.graphics_image_count)
            return {};
        const state = this.getGraphicsState();
        const used = this.wasm.exports.graphics_bytes_used?.(this.termPtr) ?? 0;
        const capacity = this.wasm.exports.graphics_capacity?.(this.termPtr) ?? limit;
        const rejected = this.wasm.exports.graphics_rejected?.(this.termPtr) ?? 0;
        const evicted = this.wasm.exports.graphics_evicted?.(this.termPtr) ?? 0;
        return {
            graphics: {
                capacity: Number.isSafeInteger(capacity) ? capacity : limit,
                used: Number.isSafeInteger(used) ? used : 0,
                imageCount: state?.images.length ?? 0,
                placementCount: state?.placements.length ?? 0,
                rejected: Number.isSafeInteger(rejected) ? rejected : 0,
                evicted: Number.isSafeInteger(evicted) ? evicted : 0,
                saturated: limit > 0 && used >= limit,
            },
        };
    }
    dispose() {
        if (this._disposed)
            return;
        this._disposed = true;
        this._deinitTerminal();
        this._cols = 0;
        this._rows = 0;
    }
    _deinitTerminal() {
        this._positionOwner = {};
        if (this.termPtr !== 0) {
            try {
                this.wasm.exports.deinit(this.termPtr);
            }
            catch {
                // Disposal is best-effort when an older or already-invalid WASM
                // instance is supplied by an application.
            }
        }
        this.termPtr = 0;
        for (const [ptr, size] of [
            [this._viewportBufPtr, this._viewportBufSize],
            [this._scrollbackBufPtr, this._scrollbackBufSize],
            [this._graphemeBufPtr, this._graphemeBufSize],
            [this._hyperlinkBufPtr, this._hyperlinkBufSize],
            [this._graphicsBufPtr, this._graphicsBufSize],
        ])
            if (ptr !== 0)
                freeBuffer(this.wasm, ptr, size);
        this._viewportBufPtr =
            this._scrollbackBufPtr =
                this._graphemeBufPtr =
                    this._hyperlinkBufPtr =
                        this._graphicsBufPtr =
                            0;
        this._viewportBufSize = this._scrollbackBufSize = this._graphicsBufSize = 0;
        this._viewportView = this._scrollbackView = null;
        this._scrollbackOffset = -1;
        this._scrollbackLen = 0;
        this._viewportStale = true;
        this._graphicsState = null;
    }
    // -- Side outputs --
    getTitle() {
        if (this._disposed || this.termPtr === 0)
            return null;
        const { get_title_len, get_title_ptr, memory } = this.wasm.exports;
        if (!get_title_len || !get_title_ptr)
            return null;
        const len = get_title_len(this.termPtr);
        if (len < 0)
            return null;
        return new TextDecoder().decode(new Uint8Array(memory.buffer, get_title_ptr(this.termPtr), len));
    }
    getBellCount() {
        if (this._disposed || this.termPtr === 0)
            return 0;
        return this.wasm.exports.get_bell_count?.(this.termPtr) ?? 0;
    }
    getWorkingDirectory() {
        if (this._disposed || this.termPtr === 0)
            return null;
        const { get_working_directory_len, get_working_directory_ptr, memory } = this.wasm.exports;
        if (!get_working_directory_len || !get_working_directory_ptr)
            return null;
        const len = get_working_directory_len(this.termPtr);
        if (!Number.isInteger(len) || len < 0 || len > 2047)
            return null;
        return new TextDecoder("utf-8", { ignoreBOM: true }).decode(new Uint8Array(memory.buffer, get_working_directory_ptr(this.termPtr), len));
    }
    getClipboardWrite() {
        if (this._disposed || this.termPtr === 0)
            return null;
        const { get_clipboard_write_len, get_clipboard_write_ptr, memory } = this.wasm.exports;
        if (!get_clipboard_write_len || !get_clipboard_write_ptr)
            return null;
        const len = get_clipboard_write_len(this.termPtr);
        if (len < 0)
            return null;
        return new TextDecoder("utf-8", { ignoreBOM: true }).decode(new Uint8Array(memory.buffer, get_clipboard_write_ptr(this.termPtr), len));
    }
    findPrompt(row, direction) {
        const find = this.wasm.exports.find_prompt;
        if (this._disposed ||
            this.termPtr === 0 ||
            !find ||
            !Number.isInteger(row) ||
            row < 0 ||
            row > MAX_WASM_U32 ||
            (direction !== -1 && direction !== 1))
            return null;
        const result = find(this.termPtr, row, direction);
        return Number.isInteger(result) && result >= 0 ? result : null;
    }
    getShellIntegrationState() {
        if (this._disposed || this.termPtr === 0)
            return null;
        const { get_shell_phase, get_shell_exit_code } = this.wasm.exports;
        if (!get_shell_phase || !get_shell_exit_code)
            return null;
        const phase = get_shell_phase(this.termPtr);
        if (!Number.isInteger(phase) || phase < 0 || phase >= SHELL_PHASES.length)
            return null;
        const exitCode = get_shell_exit_code(this.termPtr);
        return {
            phase: SHELL_PHASES[phase],
            exitCode: Number.isInteger(exitCode) ? exitCode : null,
        };
    }
    getResponse() {
        if (this._disposed || this.termPtr === 0)
            return null;
        const bufSize = 4096;
        const bufPtr = allocBuffer(this.wasm, bufSize);
        if (bufPtr === 0)
            return null;
        const len = this.wasm.exports.read_response(this.termPtr, bufPtr, bufSize);
        if (len === 0) {
            freeBuffer(this.wasm, bufPtr, bufSize);
            return null;
        }
        const bytes = new Uint8Array(this.wasm.exports.memory.buffer, bufPtr, len);
        const text = new TextDecoder().decode(bytes);
        freeBuffer(this.wasm, bufPtr, bufSize);
        return text;
    }
    // -- Scrollback --
    getScrollbackCount() {
        if (this._disposed || this.termPtr === 0)
            return 0;
        return this.wasm.exports.get_scrollback_count(this.termPtr);
    }
    getScrollbackDiscardedCount() {
        if (this._disposed || this.termPtr === 0)
            return 0;
        return this.wasm.exports.get_scrollback_discarded_count(this.termPtr);
    }
    getScrollbackCell(offset, col) {
        if (this._disposed || this.termPtr === 0)
            return BLANK_CELL;
        const len = this._ensureScrollbackLine(offset);
        const view = this._scrollbackView;
        if (!view || col >= len)
            return BLANK_CELL;
        const cell = parseCell(view, col * this._cellBytes, this._cellBytes);
        const result = {
            char: cell.codepoint || 32,
            fg: DEFAULT_COLOR,
            bg: DEFAULT_COLOR,
            flags: cell.flags,
            width: cell.width,
        };
        if (cell.underlineStyle !== undefined)
            result.underlineStyle = cell.underlineStyle;
        if (cell.underlineRgb !== undefined)
            result.underlineRgb = cell.underlineRgb;
        if (cell.hasGrapheme)
            result.chars = this._readScrollbackGrapheme(offset, col);
        if (cell.spacerHead)
            result.spacerHead = true;
        if (cell.hasHyperlink)
            Object.assign(result, this._readHyperlink(offset, col, true));
        if (cell.colorFlags & 1)
            result.fgRgb = packRgb(cell.fgR, cell.fgG, cell.fgB);
        if (cell.colorFlags & 2)
            result.bgRgb = packRgb(cell.bgR, cell.bgG, cell.bgB);
        return result;
    }
    getScrollbackLineLen(offset) {
        if (this._disposed || this.termPtr === 0)
            return 0;
        return this._ensureScrollbackLine(offset);
    }
    getScrollbackRowMetadata(offset) {
        return this._readRowMetadata(this.wasm.exports.get_scrollback_row_wraps, offset);
    }
    // -- Debug --
    getUnhandledSequences() {
        return [];
    }
    // -- Internal helpers --
    _readRowMetadata(read, index) {
        if (this._disposed ||
            this.termPtr === 0 ||
            !read ||
            !Number.isInteger(index) ||
            index < 0 ||
            index > MAX_WASM_U32)
            return null;
        const flags = read(this.termPtr, index);
        if (flags < 0)
            return null;
        return {
            wrapsToNext: (flags & 1) !== 0,
            continuesPrevious: (flags & 2) !== 0,
        };
    }
    /** Lines of history to keep; extra lines are dropped from the oldest end. */
    setScrollbackLines(lines) {
        assertScrollbackLines(lines);
        const apply = this.wasm.exports.set_scrollback_lines;
        if (!apply)
            throw new Error("This WASM build cannot set scrollback in lines");
        if (this._disposed)
            return;
        this._scrollbackLines = lines;
        if (this.termPtr)
            apply(this.termPtr, lines);
    }
    /** Update host defaults while preserving application overrides and parser state. */
    setThemeColors(colors, options) {
        const values = [
            colors.foreground,
            colors.background,
            colors.cursor,
            ...colors.palette,
        ];
        if (colors.palette.length !== 16 ||
            values.some((value) => !Number.isInteger(value) || value < 0 || value > 0xffffff))
            throw new RangeError("Theme colors must be 24-bit RGB values with exactly 16 palette entries");
        if (this._disposed)
            return;
        this._themeColors = { ...colors, palette: [...colors.palette] };
        this._foregroundRgb = colors.foreground;
        this._backgroundRgb = colors.background;
        const apply = this.wasm.exports.set_theme_colors;
        if (!this.termPtr || !apply)
            return;
        const bytes = values.length * 4;
        const ptr = allocBuffer(this.wasm, bytes);
        try {
            const view = new DataView(this.wasm.exports.memory.buffer, ptr, bytes);
            values.forEach((value, index) => view.setUint32(index * 4, value, true));
            apply(this.termPtr, ptr, options?.quiet ? 1 : 0);
            this._invalidate();
        }
        finally {
            freeBuffer(this.wasm, ptr, bytes);
        }
    }
    _invalidate() {
        this._viewportStale = true;
        this._scrollbackOffset = -1;
        // Graphics state is an O(records) snapshot. Mark it stale here and let
        // the renderer/resource inspector request it when it is actually needed.
        this._graphicsState = null;
    }
    _decodeGrapheme(len) {
        if (len === 0 || this._graphemeBufPtr === 0)
            return undefined;
        return new TextDecoder().decode(new Uint8Array(this.wasm.exports.memory.buffer, this._graphemeBufPtr, len));
    }
    _ensureGraphemeBuffer(required) {
        if (required <= this._graphemeBufSize)
            return;
        if (this._graphemeBufPtr !== 0) {
            freeBuffer(this.wasm, this._graphemeBufPtr, this._graphemeBufSize);
        }
        this._graphemeBufSize = required;
        this._graphemeBufPtr = allocBuffer(this.wasm, required);
    }
    _ensureHyperlinkBuffer(required) {
        if (required <= this._hyperlinkBufSize)
            return;
        if (this._hyperlinkBufPtr !== 0) {
            freeBuffer(this.wasm, this._hyperlinkBufPtr, this._hyperlinkBufSize);
        }
        this._hyperlinkBufSize = required;
        this._hyperlinkBufPtr = allocBuffer(this.wasm, required);
    }
    _readHyperlink(rowOrOffset, col, scrollback) {
        if (this._hyperlinkBufPtr === 0)
            return undefined;
        const read = scrollback
            ? this.wasm.exports.get_scrollback_hyperlink
            : this.wasm.exports.get_viewport_hyperlink;
        let len = read(this.termPtr, rowOrOffset, col, this._hyperlinkBufPtr, this._hyperlinkBufSize);
        if (len > this._hyperlinkBufSize) {
            this._ensureHyperlinkBuffer(len);
            if (this._hyperlinkBufPtr === 0)
                return undefined;
            len = read(this.termPtr, rowOrOffset, col, this._hyperlinkBufPtr, this._hyperlinkBufSize);
        }
        if (len === 0 || len > this._hyperlinkBufSize)
            return undefined;
        const text = new TextDecoder().decode(new Uint8Array(this.wasm.exports.memory.buffer, this._hyperlinkBufPtr, len));
        const [linkUri, linkId = "", implicitId = ""] = text.split("\0");
        if (!linkUri)
            return undefined;
        const linkKey = linkId
            ? `e\0${linkId}\0${linkUri}`
            : `g\0${implicitId}\0${linkUri}`;
        return {
            linkUri,
            linkId: linkId || undefined,
            linkKey,
        };
    }
    _readGrapheme(row, col) {
        if (this._graphemeBufPtr === 0 || !this.wasm.exports.get_viewport_grapheme)
            return undefined;
        let len = this.wasm.exports.get_viewport_grapheme(this.termPtr, row, col, this._graphemeBufPtr, this._graphemeBufSize);
        if (len > this._graphemeBufSize) {
            this._ensureGraphemeBuffer(len);
            len = this.wasm.exports.get_viewport_grapheme(this.termPtr, row, col, this._graphemeBufPtr, this._graphemeBufSize);
        }
        return this._decodeGrapheme(len);
    }
    _readScrollbackGrapheme(offset, col) {
        if (this._graphemeBufPtr === 0 ||
            !this.wasm.exports.get_scrollback_grapheme)
            return undefined;
        let len = this.wasm.exports.get_scrollback_grapheme(this.termPtr, offset, col, this._graphemeBufPtr, this._graphemeBufSize);
        if (len > this._graphemeBufSize) {
            this._ensureGraphemeBuffer(len);
            len = this.wasm.exports.get_scrollback_grapheme(this.termPtr, offset, col, this._graphemeBufPtr, this._graphemeBufSize);
        }
        return this._decodeGrapheme(len);
    }
    _allocViewportBuffer() {
        if (this._viewportBufPtr !== 0) {
            freeBuffer(this.wasm, this._viewportBufPtr, this._viewportBufSize);
        }
        this._viewportBufSize = this._cols * this._rows * this._cellBytes;
        this._viewportBufPtr = allocBuffer(this.wasm, this._viewportBufSize);
        this._viewportView = null;
        this._viewportStale = true;
        if (this._scrollbackBufPtr !== 0) {
            freeBuffer(this.wasm, this._scrollbackBufPtr, this._scrollbackBufSize);
        }
        this._scrollbackBufSize = this._cols * this._cellBytes;
        this._scrollbackBufPtr = allocBuffer(this.wasm, this._scrollbackBufSize);
        this._scrollbackView = null;
        this._scrollbackOffset = -1;
    }
    /**
     * Decode one scrollback row into the shared buffer, at most once per row
     * per invalidation, and return its length. The renderer reads a row column
     * by column, so without this each cell would cost a page-list walk.
     */
    _ensureScrollbackLine(offset) {
        if (this._scrollbackBufPtr === 0)
            return 0;
        if (this._scrollbackOffset !== offset) {
            const read = this._cellBytes === CELL_BYTES_V2
                ? this.wasm.exports.get_scrollback_line_v2
                : this.wasm.exports.get_scrollback_line;
            this._scrollbackLen = read(this.termPtr, offset, this._scrollbackBufPtr, this._cols);
            this._scrollbackOffset = offset;
        }
        // Growing WASM memory detaches the view, and a cached row outlives any
        // grow an unrelated read triggers in between, so check on hits too.
        if (this._scrollbackView?.buffer !== this.wasm.exports.memory.buffer) {
            this._scrollbackView = new DataView(this.wasm.exports.memory.buffer, this._scrollbackBufPtr, this._scrollbackBufSize);
        }
        return this._scrollbackLen;
    }
    _ensureViewport() {
        if (this._viewportStale) {
            this.wasm.exports.update(this.termPtr);
            const read = this._cellBytes === CELL_BYTES_V2
                ? this.wasm.exports.get_viewport_v2
                : this.wasm.exports.get_viewport;
            read(this.termPtr, this._viewportBufPtr);
            this._viewportStale = false;
            // The update may have grown memory; rebuild over the current buffer.
            this._viewportView = null;
        }
        // Reading memory.buffer for every cell is costly. Memory growth detaches
        // the old buffer, and a detached view throws on byteLength.
        if (this._viewportView) {
            try {
                this._viewportView.byteLength;
                return;
            }
            catch {
                this._viewportView = null;
            }
        }
        this._viewportView = new DataView(this.wasm.exports.memory.buffer, this._viewportBufPtr, this._viewportBufSize);
    }
}
//# sourceMappingURL=ghostty-core.js.map