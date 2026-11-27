import { describe, expect, it } from "vitest";
import { encodeQrMatrix, qrSvgPath } from "../src/renderer/utils/qrcode";

describe("qrcode encoder", () => {
  it("encodes short URLs into version 2+ with valid finder patterns", () => {
    const m = encodeQrMatrix("https://guizhi.couleurapp.com");
    expect(m.version).toBeGreaterThanOrEqual(2);
    expect(m.size).toBe(m.version * 4 + 17);
    for (let i = 0; i < 7; i++) {
      expect(m.modules[0][i]).toBe(true);
      expect(m.modules[6][i]).toBe(true);
      expect(m.modules[i][0]).toBe(true);
      expect(m.modules[i][6]).toBe(true);
    }
    expect(m.modules[3][3]).toBe(true);
  });

  it("encodes HarmonyOS pairing URI into SVG path", () => {
    const uri =
      "guizhi://connect?origin=https%3A%2F%2Fguizhi.couleurapp.com&token=gzt_0123456789abcdef0123456789abcdef0123456789&name=Mate80ProMax";
    const m = encodeQrMatrix(uri);
    expect(m.version).toBeGreaterThanOrEqual(6);
    const svg = qrSvgPath(m, 4);
    expect(svg.viewBox).toBe(`0 0 ${m.size + 8} ${m.size + 8}`);
    expect(svg.path.startsWith("M")).toBe(true);
    expect(svg.path.length).toBeGreaterThan(200);
  });
});
