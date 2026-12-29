// Preloaded with `node -r`: pins the clock and seeds Math.random so captures are reproducible.
const RealDate = Date;
const FIXED = RealDate.UTC(2026, 11, 23, 13, 37, 21);
class FakeDate extends RealDate {
  constructor(...a) { if (a.length === 0) super(FIXED); else super(...a); }
  static now() { return FIXED; }
}
global.Date = FakeDate;
let s = 0x9e3779b9;
Math.random = function () { // mulberry32
  s |= 0; s = (s + 0x6d2b79f5) | 0;
  let t = Math.imul(s ^ (s >>> 15), 1 | s);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};
