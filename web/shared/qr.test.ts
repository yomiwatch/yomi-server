import { describe, expect, it } from "vitest";
import { formatBits, maxBytes, qrMatrix, qrPath, reedSolomon } from "./qr";

// "HELLO WORLD" in byte mode, version 1-M, drawn by qrMatrix and read back by
// an independent QR decoder (Core Image) when this test was written.
const helloWorld = `
#######.##..#.#######
#.....#....#..#.....#
#.###.#..#.#..#.###.#
#.###.#.#..#..#.###.#
#.###.#.###.#.#.###.#
#.....#.#..#..#.....#
#######.#.#.#.#######
........#..##........
#...#.######.#####..#
...#....#.###....####
..######..##.##.#..#.
#####...##...#.......
#####.#.#.#.#.##..##.
........#.#.####.#.##
#######.###.#.#.##.#.
#.....#..#.###.##..##
#.###.#.##.#.##...##.
#.###.#..#..#...##.##
#.###.#..###...###...
#.....#....#.#.......
#######.#########.#.#`;

const rows = (m: boolean[][]) => m.map((r) => r.map((c) => (c ? "#" : ".")).join(""));

describe("reedSolomon", () => {
  it("matches the known error correction of the 1-M example", () => {
    // The data codewords and error correction of the ISO 18004 / Thonky 1-M
    // example "HELLO WORLD" (alphanumeric mode).
    const data = [32, 91, 11, 120, 209, 114, 220, 77, 67, 64, 236, 17, 236, 17, 236, 17];
    expect(reedSolomon(data, 10)).toEqual([196, 35, 39, 119, 235, 215, 231, 226, 93, 23]);
  });
});

describe("formatBits", () => {
  it("gives the known format strings for level M", () => {
    expect(formatBits(0).toString(2).padStart(15, "0")).toBe("101010000010010");
    expect(formatBits(5).toString(2).padStart(15, "0")).toBe("100000011001110");
  });
});

describe("qrMatrix", () => {
  it("draws a known code", () => {
    expect(rows(qrMatrix("HELLO WORLD")).join("\n")).toBe(helloWorld.trim());
  });

  it("grows the version with the text and keeps the finder patterns", () => {
    const sizes = [1, 20, 60, 120, maxBytes].map((n) => qrMatrix("x".repeat(n)).length);
    expect(sizes).toEqual([21, 25, 33, 45, 57]);
    const m = qrMatrix("x".repeat(maxBytes));
    // The three finder patterns: a dark 7x7 ring around a dark 3x3 centre.
    for (const [x, y] of [[0, 0], [m.length - 7, 0], [0, m.length - 7]]) {
      expect(m[y][x] && m[y + 6][x + 6] && m[y + 3][x + 3] && !m[y + 1][x + 1]).toBe(true);
    }
  });

  it("refuses text that does not fit", () => {
    expect(() => qrMatrix("x".repeat(maxBytes + 1))).toThrow(RangeError);
  });
});

describe("qrPath", () => {
  it("draws a run of dark modules as one rectangle inside the quiet zone", () => {
    expect(qrPath([[true, true, false], [false, false, true]], 1)).toBe("M1 1h2v1h-2zM3 2h1v1h-1z");
  });
});
