/**
 * Low-level typed bindings to the ghostty-vt WASM module built from
 * our Zig export layer (zig/src/wasm_api.zig).
 *
 * Each exported Zig function maps 1:1 to a property on GhosttyExports.
 * This module handles WASM loading, memory management, and cell parsing.
 */
const CELL_BYTES = 16;
export const CELL_BYTES_V2 = 20;
const UNDERLINE_STYLES = [
    "none",
    "single",
    "double",
    "curly",
    "dotted",
    "dashed",
];
const REMEDY = "Serve the binary from your app and pass its URL: " +
    'GhosttyCore.load({ wasmPath: "/ghostty-vt.wasm" }). The file ships with ' +
    "the package as @wterm/ghostty/ghostty-vt.wasm. See the Bundlers section " +
    "of the @wterm/ghostty README.";
/**
 * Resolve the binary that ships with the package.
 *
 * Bundlers that implement the `new URL(..., import.meta.url)` asset pattern
 * rewrite this to an emitted asset. Ones that do not leave `import.meta.url`
 * pointing at the build machine's copy of this file.
 */
function defaultWasmUrl() {
    return new URL("../wasm/ghostty-vt.wasm", import.meta.url).href;
}
/** `\0asm`. A 404 HTML page otherwise dies as "expected magic word". */
function hasWasmMagic(bytes) {
    if (bytes.byteLength < 4)
        return false;
    const head = new Uint8Array(bytes, 0, 4);
    return (head[0] === 0x00 && head[1] === 0x61 && head[2] === 0x73 && head[3] === 0x6d);
}
// Share code, never instances or memory. Bound retention for hosts that load
// many different asset URLs, and share in-flight compilation as well.
const modules = new Map();
const MAX_CACHED_MODULES = 4;
async function compileWasm(url) {
    const response = await fetch(url);
    if (!response.ok) {
        throw new Error(`@wterm/ghostty: fetching ${url} returned ${response.status} ` +
            `${response.statusText}. ${REMEDY}`);
    }
    if (typeof WebAssembly.compileStreaming === "function" &&
        response.headers.get("Content-Type")?.trim().toLowerCase() ===
            "application/wasm") {
        try {
            return await WebAssembly.compileStreaming(response.clone());
        }
        catch {
            // Keep the original response for engines that reject streaming, and
            // preserve the useful non-WASM-body diagnostic below. No second fetch.
        }
    }
    const bytes = await response.arrayBuffer();
    if (!hasWasmMagic(bytes)) {
        throw new Error(`@wterm/ghostty: ${url} did not return a WASM module. ${REMEDY}`);
    }
    return WebAssembly.compile(bytes);
}
function loadModule(url) {
    const cached = modules.get(url);
    if (cached) {
        // Keep recently used assets when another URL displaces a cache entry.
        modules.delete(url);
        modules.set(url, cached);
        return cached;
    }
    const pending = compileWasm(url).catch((error) => {
        // An evicted request must not remove a newer attempt for the same URL.
        if (modules.get(url) === pending)
            modules.delete(url);
        throw error;
    });
    modules.set(url, pending);
    if (modules.size > MAX_CACHED_MODULES)
        modules.delete(modules.keys().next().value);
    return pending;
}
/**
 * Load the ghostty-vt WASM module.
 *
 * @param wasmUrl - URL or path to the .wasm file. Defaults to the
 *   committed binary at `../wasm/ghostty-vt.wasm`.
 */
export async function loadGhosttyWasm(wasmUrl) {
    let url = wasmUrl ?? defaultWasmUrl();
    // A file: URL in a browser is a build-machine path that survived bundling.
    // fetch() reports it as a bare "Failed to fetch", which names neither the
    // cause nor the fix.
    if (wasmUrl === undefined &&
        url.startsWith("file:") &&
        typeof document !== "undefined") {
        throw new Error(`@wterm/ghostty: your bundler resolved the WASM URL to ${url}, a path ` +
            `on the machine that built the bundle, so the browser cannot fetch ` +
            `it. ${REMEDY}`);
    }
    // Relative paths follow the current page/worker base, including <base>.
    // Resolving before caching avoids reusing an asset after that base changes.
    if (typeof document !== "undefined")
        url = new URL(url, document.baseURI).href;
    else if (typeof location !== "undefined")
        url = new URL(url, location.href).href;
    const module = await loadModule(url);
    let wasmMemory;
    const instance = await WebAssembly.instantiate(module, {
        env: {
            log(ptr, len) {
                const text = new TextDecoder().decode(new Uint8Array(wasmMemory.buffer, ptr, len));
                console.log("[ghostty-vt]", text);
            },
        },
    });
    wasmMemory = instance.exports.memory;
    const exports = instance.exports;
    return { exports, instance };
}
/**
 * Parse a single cell from the viewport buffer at the given byte offset.
 * The buffer layout matches the selected cell export from wasm_api.zig.
 */
export function parseCell(view, byteOffset, cellBytes = CELL_BYTES) {
    const colorFlags = view.getUint8(byteOffset + 12);
    const contentFlags = view.getUint8(byteOffset + 13);
    const cell = {
        codepoint: view.getUint32(byteOffset, true),
        fgR: view.getUint8(byteOffset + 4),
        fgG: view.getUint8(byteOffset + 5),
        fgB: view.getUint8(byteOffset + 6),
        bgR: view.getUint8(byteOffset + 7),
        bgG: view.getUint8(byteOffset + 8),
        bgB: view.getUint8(byteOffset + 9),
        flags: view.getUint8(byteOffset + 10),
        width: view.getUint8(byteOffset + 11),
        colorFlags,
        hasGrapheme: (contentFlags & 1) !== 0,
        hasHyperlink: (contentFlags & 2) !== 0,
        spacerHead: (contentFlags & 4) !== 0,
    };
    // History scans decode millions of cells. Assign the extended fields
    // directly instead of allocating and spreading another object per cell.
    if (cellBytes === CELL_BYTES_V2) {
        cell.underlineStyle = UNDERLINE_STYLES[view.getUint8(byteOffset + 16)];
        cell.underlineRgb =
            colorFlags & 4
                ? (view.getUint8(byteOffset + 17) << 16) |
                    (view.getUint8(byteOffset + 18) << 8) |
                    view.getUint8(byteOffset + 19)
                : undefined;
    }
    return cell;
}
/** Byte size of one cell in the viewport buffer. */
export { CELL_BYTES };
/**
 * Allocate a buffer in WASM memory and return its pointer.
 * The caller must free it with freeBuffer when done.
 */
export function allocBuffer(wasm, size) {
    if (!Number.isSafeInteger(size) || size <= 0 || size > 0xffffffff)
        return 0;
    try {
        return wasm.exports.alloc_buffer(size);
    }
    catch {
        return 0;
    }
}
/** Free a buffer previously allocated with allocBuffer. */
export function freeBuffer(wasm, ptr, size) {
    if (ptr === 0 || !Number.isSafeInteger(size) || size <= 0)
        return;
    try {
        wasm.exports.free_buffer(ptr, size);
    }
    catch {
        // A failed cleanup must not turn a recoverable terminal read into a throw.
    }
}
export const GRAPHICS_IMAGE_BYTES = 16;
export const GRAPHICS_PLACEMENT_BYTES = 60;
export function readGraphicsImages(wasm, termPtr, bufPtr, capacity) {
    const read = wasm.exports.graphics_images;
    if (!read || !Number.isSafeInteger(capacity) || capacity < 0)
        return [];
    let count;
    try {
        count = read(termPtr, bufPtr, capacity);
    }
    catch {
        return [];
    }
    if (!Number.isSafeInteger(count) || count < 0 || count > capacity)
        return [];
    const byteLength = count * GRAPHICS_IMAGE_BYTES;
    if (!Number.isSafeInteger(byteLength))
        return [];
    let view;
    try {
        view = new DataView(wasm.exports.memory.buffer, bufPtr, byteLength);
    }
    catch {
        return [];
    }
    const result = [];
    for (let i = 0; i < count; i++) {
        const offset = i * GRAPHICS_IMAGE_BYTES;
        result.push({
            imageId: view.getUint32(offset, true),
            version: view.getUint32(offset + 4, true),
            width: view.getUint32(offset + 8, true),
            height: view.getUint32(offset + 12, true),
        });
    }
    return result;
}
export function readGraphicsPlacements(wasm, termPtr, bufPtr, capacity) {
    const read = wasm.exports.graphics_placements;
    if (!read || !Number.isSafeInteger(capacity) || capacity < 0)
        return [];
    let count;
    try {
        count = read(termPtr, bufPtr, capacity);
    }
    catch {
        return [];
    }
    if (!Number.isSafeInteger(count) || count < 0 || count > capacity)
        return [];
    const byteLength = count * GRAPHICS_PLACEMENT_BYTES;
    if (!Number.isSafeInteger(byteLength))
        return [];
    let view;
    try {
        view = new DataView(wasm.exports.memory.buffer, bufPtr, byteLength);
    }
    catch {
        return [];
    }
    const result = [];
    for (let i = 0; i < count; i++) {
        const offset = i * GRAPHICS_PLACEMENT_BYTES;
        const imageId = view.getUint32(offset, true);
        const placementId = view.getUint32(offset + 4, true);
        const placementTag = view.getUint32(offset + 56, true);
        result.push({
            placementKey: `${imageId}:${placementId}:${placementTag}`,
            imageId,
            imageVersion: view.getUint32(offset + 8, true),
            row: view.getUint32(offset + 12, true),
            col: view.getUint32(offset + 16, true),
            offsetX: view.getUint32(offset + 20, true),
            offsetY: view.getUint32(offset + 24, true),
            sourceX: view.getUint32(offset + 28, true),
            sourceY: view.getUint32(offset + 32, true),
            sourceWidth: view.getUint32(offset + 36, true),
            sourceHeight: view.getUint32(offset + 40, true),
            columns: view.getUint32(offset + 44, true),
            rows: view.getUint32(offset + 48, true),
            z: view.getInt32(offset + 52, true),
        });
    }
    return result;
}
/**
 * Write a UTF-8 string into WASM memory and call the terminal's write
 * function. Handles allocation/deallocation of the transfer buffer.
 */
export function writeString(wasm, termPtr, str, afterChunk) {
    const encoded = new TextEncoder().encode(str);
    writeBytes(wasm, termPtr, encoded, afterChunk);
}
/**
 * Write raw bytes into the terminal. Handles allocation/deallocation
 * of the transfer buffer.
 */
export function writeBytes(wasm, termPtr, data, afterChunk) {
    let offset = 0;
    while (offset < data.length) {
        const length = Math.min(data.length - offset, 8192);
        const bufPtr = allocBuffer(wasm, length);
        if (bufPtr === 0)
            return;
        try {
            new Uint8Array(wasm.exports.memory.buffer, bufPtr, length).set(data.subarray(offset, offset + length));
            wasm.exports.write(termPtr, bufPtr, length);
        }
        finally {
            freeBuffer(wasm, bufPtr, length);
        }
        offset += length;
        afterChunk?.();
    }
}
//# sourceMappingURL=wasm-bindings.js.map