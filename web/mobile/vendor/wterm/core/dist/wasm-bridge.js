import { loadWasmModule } from "./wasm-loading.js";
/** Set in a cell char when the low bits index the core's grapheme cluster table. */
const CLUSTER_BIT = 0x80000000;
const DEFAULT_COLOR = 256;
export class WasmBridge {
    get dv() {
        if (this._dvBuffer !== this.memory.buffer) {
            this._dvBuffer = this.memory.buffer;
            this._dv = new DataView(this.memory.buffer);
        }
        return this._dv;
    }
    constructor(instance) {
        this.gridPtr = 0;
        this.dirtyPtr = 0;
        this.writeBufferPtr = 0;
        this.cellSize = 12;
        this.gridStride = 0;
        this.encoder = new TextEncoder();
        this.decoder = new TextDecoder();
        this._dvBuffer = null;
        this.clusterCache = new Map();
        this.linkCache = new Map();
        this.clearedRowIds = new Uint32Array(0);
        this.exports = instance.exports;
        this.memory = this.exports.memory;
    }
    static async load(url) {
        const module = await loadWasmModule(url);
        const instance = await WebAssembly.instantiate(module);
        return new WasmBridge(instance);
    }
    init(cols, rows) {
        this.exports.init(cols, rows);
        this.linkCache.clear();
        this.clusterCache.clear();
        this._updatePointers();
    }
    _updatePointers() {
        this.gridPtr = this.exports.getGridPtr();
        this.dirtyPtr = this.exports.getDirtyPtr();
        this.writeBufferPtr = this.exports.getWriteBuffer();
        this.cellSize = this.exports.getCellSize();
        this.gridStride = this.exports.getGridStride();
    }
    writeString(str, afterChunk) {
        // Encode straight into the input buffer: no intermediate byte array.
        let index = 0;
        while (index < str.length) {
            // A window of 8192 units never fits a trailing lone surrogate (at least
            // 8191 bytes plus 3), so encodeInto stops before splitting a pair.
            const buf = new Uint8Array(this.memory.buffer, this.writeBufferPtr, 8192);
            const { read, written } = this.encoder.encodeInto(str.substring(index, index + 8192), buf);
            this.exports.writeBytes(written);
            // Escape sequences can swap the active screen and its backing storage.
            this._updatePointers();
            index += read;
            afterChunk?.();
        }
    }
    writeRaw(data, afterChunk) {
        let offset = 0;
        while (offset < data.length) {
            const chunk = Math.min(data.length - offset, 8192);
            const buf = new Uint8Array(this.memory.buffer, this.writeBufferPtr, 8192);
            buf.set(data.subarray(offset, offset + chunk));
            this.exports.writeBytes(chunk);
            // Escape sequences can swap the active screen and its backing storage.
            this._updatePointers();
            offset += chunk;
            afterChunk?.();
        }
    }
    getCell(row, col) {
        const offset = this.gridPtr + (row * this.gridStride + col) * this.cellSize;
        const dv = this.dv;
        const result = {
            char: dv.getUint32(offset, true),
            fg: dv.getUint16(offset + 4, true),
            bg: dv.getUint16(offset + 6, true),
            flags: dv.getUint8(offset + 8),
            width: dv.getUint8(offset + 9),
        };
        this._resolveCluster(result);
        this._resolveRgb(result);
        Object.assign(result, this._readLink(dv.getUint16(offset + 10, true)));
        return result;
    }
    /** Theme defaults reported to OSC 10 and OSC 11 queries. */
    setThemeColors(colors, options) {
        this.exports.setThemeColors?.(colors.foreground, colors.background, options?.quiet ? 1 : 0);
    }
    /** Lines of history to keep; extra lines are dropped from the oldest end. */
    setScrollbackLines(lines) {
        assertScrollbackLines(lines);
        const set = this.exports.setScrollbackLines;
        if (!set)
            throw new Error("This WASM build cannot change its scrollback");
        if (!set(lines))
            throw new Error("Could not allocate the scrollback");
    }
    /** Times the history was cleared, as by CSI 3 J or reinitialization. */
    getScrollbackClearCount() {
        return this.exports.getScrollbackClearCount?.() ?? 0;
    }
    /** Raw hyperlink table index of a grid cell; 0 when it has no link. */
    getCellLinkIndex(row, col) {
        const offset = this.gridPtr + (row * this.gridStride + col) * this.cellSize;
        return this.dv.getUint16(offset + 10, true);
    }
    /** Raw hyperlink table index of a scrollback cell; 0 when it has no link. */
    getScrollbackLinkIndex(offset, col) {
        const ptr = this.exports.getScrollbackLine(offset);
        return this.dv.getUint16(ptr + col * this.cellSize + 10, true);
    }
    isDirtyRow(row) {
        if (this.isRowContentDirty(row))
            return true;
        const id = this.getRowId(row);
        return id === null
            ? this.exports.getRowId !== undefined
            : id !== this.clearedRowIds[row];
    }
    isRowContentDirty(row) {
        return (new Uint8Array(this.memory.buffer, this.dirtyPtr, this.getRows())[row] !==
            0);
    }
    getRowId(row) {
        if (!Number.isInteger(row) || row < 0 || row >= this.getRows())
            return null;
        const id = this.exports.getRowId?.(row) ?? 0;
        return id === 0 ? null : id >>> 0;
    }
    clearDirty() {
        const getRowId = this.exports.getRowId;
        if (getRowId) {
            const rows = this.getRows();
            if (this.clearedRowIds.length !== rows) {
                this.clearedRowIds = new Uint32Array(rows);
            }
            for (let row = 0; row < rows; row++) {
                this.clearedRowIds[row] = getRowId(row);
            }
        }
        this.exports.clearDirty();
    }
    getCursor() {
        const shape = this.exports.getCursorShape?.() ?? 0;
        return {
            row: this.exports.getCursorRow(),
            col: this.exports.getCursorCol(),
            visible: this.exports.getCursorVisible() !== 0,
            shape: shape === 1 ? "underline" : shape === 2 ? "bar" : "block",
            blinking: (this.exports.getCursorBlinking?.() ?? 0) !== 0,
        };
    }
    getCols() {
        return this.exports.getCols();
    }
    getRows() {
        return this.exports.getRows();
    }
    cursorKeysApp() {
        return this.exports.getCursorKeysApp() !== 0;
    }
    bracketedPaste() {
        return this.exports.getBracketedPaste() !== 0;
    }
    usingAltScreen() {
        return this.exports.getUsingAltScreen() !== 0;
    }
    mouseTracking() {
        const mode = this.exports.getMouseTracking();
        return mode === 1000 || mode === 1002 || mode === 1003 ? mode : 0;
    }
    mouseSgr() {
        return this.exports.getMouseSgr() !== 0;
    }
    mouseEncoding() {
        const mode = this.exports.getMouseEncoding?.();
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
            case undefined:
                return this.mouseSgr() ? "sgr" : "x10";
            default:
                return null;
        }
    }
    focusEvents() {
        return this.exports.getFocusEvents() !== 0;
    }
    synchronizedOutput() {
        return this.exports.getSynchronizedOutput() !== 0;
    }
    synchronizedOutputGeneration() {
        return this.exports.getSynchronizedOutputGeneration();
    }
    modifyOtherKeys() {
        return this.exports.getModifyOtherKeys?.() === 2 ? 2 : 0;
    }
    kittyKeyboardFlags() {
        return this.exports.getKittyKeyboardFlags?.() ?? 0;
    }
    getTitle() {
        if (this.exports.getTitleChanged() === 0)
            return null;
        const ptr = this.exports.getTitlePtr();
        const len = this.exports.getTitleLen();
        const bytes = new Uint8Array(this.memory.buffer, ptr, len);
        return this.decoder.decode(bytes);
    }
    getBellCount() {
        return this.exports.getBellCount?.() ?? 0;
    }
    getResponse() {
        const len = this.exports.getResponseLen();
        if (len === 0)
            return null;
        const ptr = this.exports.getResponsePtr();
        const bytes = new Uint8Array(this.memory.buffer, ptr, len);
        const str = this.decoder.decode(bytes);
        this.exports.clearResponse();
        return str;
    }
    getResourceState() {
        const capacity = this.exports.getHyperlinkCapacity?.();
        const used = this.exports.getHyperlinkCount?.();
        const rejected = this.exports.getHyperlinkRejectedCount?.();
        if (capacity === undefined ||
            used === undefined ||
            rejected === undefined) {
            return {};
        }
        return {
            hyperlinks: {
                capacity,
                used,
                rejected,
                saturated: used >= capacity,
            },
        };
    }
    getScrollbackCount() {
        return this.exports.getScrollbackCount();
    }
    getScrollbackDiscardedCount() {
        return this.exports.getScrollbackDiscardedCount();
    }
    getScrollbackCell(offset, col) {
        const ptr = this.exports.getScrollbackLine(offset);
        const off = ptr + col * this.cellSize;
        const dv = this.dv;
        const result = {
            char: dv.getUint32(off, true),
            fg: dv.getUint16(off + 4, true),
            bg: dv.getUint16(off + 6, true),
            flags: dv.getUint8(off + 8),
            width: dv.getUint8(off + 9),
        };
        this._resolveCluster(result);
        this._resolveRgb(result);
        Object.assign(result, this._readLink(dv.getUint16(off + 10, true)));
        return result;
    }
    getScrollbackLineLen(offset) {
        return this.exports.getScrollbackLineLen(offset);
    }
    getUnhandledSequences() {
        const count = this.exports.getDebugLogCount();
        if (count === 0)
            return [];
        const ptr = this.exports.getDebugLogPtr();
        const entrySize = this.exports.getDebugLogEntrySize();
        const maxEntries = this.exports.getDebugLogMax();
        const total = Math.min(count, maxEntries);
        const dv = new DataView(this.memory.buffer);
        const entries = [];
        const startIdx = count >= maxEntries ? count % maxEntries : 0;
        for (let i = 0; i < total; i++) {
            const idx = (startIdx + i) % maxEntries;
            const off = ptr + idx * entrySize;
            const finalByte = dv.getUint8(off);
            if (finalByte === 0)
                continue;
            const privateByte = dv.getUint8(off + 1);
            const paramCount = dv.getUint8(off + 2);
            const params = [];
            for (let p = 0; p < Math.min(paramCount, 4); p++) {
                params.push(dv.getUint16(off + 4 + p * 2, true));
            }
            entries.push({
                final: String.fromCharCode(finalByte),
                private: privateByte ? String.fromCharCode(privateByte) : "",
                paramCount,
                params,
            });
        }
        return entries;
    }
    resize(cols, rows) {
        this.exports.resizeTerminal(cols, rows);
        this._updatePointers();
    }
    _resolveCluster(cell) {
        if (cell.char < CLUSTER_BIT)
            return;
        const index = cell.char - CLUSTER_BIT;
        let chars = this.clusterCache.get(index);
        if (chars === undefined) {
            const len = this.exports.getClusterLen?.(index) ?? 0;
            chars =
                len === 0
                    ? ""
                    : this.decoder.decode(new Uint8Array(this.memory.buffer, this.exports.getClusterPtr(index), len));
            this.clusterCache.set(index, chars);
        }
        cell.char = chars.codePointAt(0) ?? 32;
        if (chars.length > String.fromCodePoint(cell.char).length)
            cell.chars = chars;
    }
    _resolveRgb(cell) {
        if (cell.fg > DEFAULT_COLOR) {
            const rgb = this._readRgb(cell.fg);
            if (rgb !== undefined)
                cell.fgRgb = rgb;
        }
        if (cell.bg > DEFAULT_COLOR) {
            const rgb = this._readRgb(cell.bg);
            if (rgb !== undefined)
                cell.bgRgb = rgb;
        }
    }
    _readRgb(index) {
        const rgb = this.exports.getColorRgb?.(index);
        if (rgb === undefined)
            return undefined;
        // WASM returns u32 as a signed i32; the 0xFFFFFFFF miss marker reads as -1.
        return rgb < 0 || rgb > 0xffffff ? undefined : rgb;
    }
    _readLink(index) {
        if (index === 0)
            return undefined;
        const cached = this.linkCache.get(index);
        if (cached)
            return cached;
        const uriLen = this.exports.getLinkUriLen(index);
        if (uriLen === 0)
            return undefined;
        const uri = this.decoder.decode(new Uint8Array(this.memory.buffer, this.exports.getLinkUriPtr(index), uriLen));
        const idLen = this.exports.getLinkIdLen(index);
        const linkId = idLen === 0
            ? undefined
            : this.decoder.decode(new Uint8Array(this.memory.buffer, this.exports.getLinkIdPtr(index), idLen));
        const value = {
            linkUri: uri,
            linkId,
            linkKey: linkId ? `e\0${linkId}\0${uri}` : `b\0${index}`,
        };
        this.linkCache.set(index, value);
        return value;
    }
}
/** Throws unless `lines` is a whole number of lines a core can count. */
function assertScrollbackLines(lines) {
    if (!Number.isInteger(lines) || lines < 0 || lines > 0xffffffff)
        throw new RangeError(`Invalid scrollback line count: ${lines}`);
}
//# sourceMappingURL=wasm-bridge.js.map