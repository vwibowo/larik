/** 32-bit words per packed cell. */
export const CELL_WORDS = 5;
/** Marks an absent 24-bit color in a packed cell. */
export const NO_RGB = 0xffffffff;
/** Set in the char word when the low bits index the update's cluster table. */
export const CLUSTER_BIT = 0x80000000;
/** Writes one cell into `out` at word offset `o`, returning its link index. */
export function packCell(cell, out, o, clusters) {
    out[o] =
        cell.chars !== undefined
            ? (CLUSTER_BIT | (clusters.push(cell.chars) - 1)) >>> 0
            : cell.char;
    out[o + 1] = (cell.fg & 0xffff) | ((cell.bg & 0xffff) << 16);
    out[o + 2] =
        (cell.flags & 0xff) |
            (((cell.width ?? 1) & 0xff) << 8) |
            (((cell.linkIndex ?? 0) & 0xffff) << 16);
    out[o + 3] = cell.fgRgb ?? NO_RGB;
    out[o + 4] = cell.bgRgb ?? NO_RGB;
}
//# sourceMappingURL=worker-protocol.js.map