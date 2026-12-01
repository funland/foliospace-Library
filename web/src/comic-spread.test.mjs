import assert from "node:assert/strict";
import test from "node:test";
import { adjacentComicAnchor, comicDirectionalAction, comicDirectionPreferenceKey, comicPageIndexes, comicReadingDirection, comicSpreadPreferenceKey } from "./comic-spread.ts";

const spread = (anchor, count, shifted) => comicPageIndexes(anchor, count, "double", shifted);
const turn = (anchor, count, shifted, direction) => adjacentComicAnchor(anchor, count, "double", shifted, direction);

test("shifts the pairing by one with a solo cover, without dropping the existing page", () => {
  assert.deepEqual(spread(0, 6, false), [0, 1]);
  assert.deepEqual(spread(0, 6, true), [0]);
  assert.deepEqual(spread(1, 6, true), [1, 2]);
  assert.deepEqual(spread(2, 6, true), [1, 2]);
  assert.deepEqual(spread(2, 6, false), [2, 3]);
  assert.deepEqual(spread(4, 6, true), [3, 4]);
});

test("keeps single, webtoon, empty or out-of-range selections independent", () => {
  for (const shifted of [false, true]) {
    assert.deepEqual(comicPageIndexes(3, 5, "single", shifted), [3]);
    assert.deepEqual(comicPageIndexes(3, 5, "webtoon", shifted), []);
    assert.deepEqual(spread(0, 1, shifted), [0]);
    assert.deepEqual(spread(0, 0, shifted), []);
    assert.deepEqual(spread(-1, 3, shifted), []);
    assert.deepEqual(spread(3, 3, shifted), []);
    assert.deepEqual(spread(NaN, 3, shifted), []);
    assert.equal(turn(0, 1, shifted, -1), null);
    assert.equal(turn(0, 1, shifted, 1), null);
  }
});

test("cover, parity and final lone page use the same mapping as navigation", () => {
  assert.equal(turn(0, 6, true, 1), 1);
  assert.equal(turn(1, 6, true, -1), 0);
  assert.equal(turn(2, 6, true, -1), 0);
  assert.equal(turn(2, 6, true, 1), 3);
  assert.equal(turn(3, 6, true, 1), 5);
  assert.deepEqual(spread(5, 6, true), [5]);
  assert.equal(turn(5, 6, true, 1), null);
  assert.deepEqual(spread(4, 5, false), [4]);
  assert.deepEqual(spread(4, 5, true), [3, 4]);
});

test("each phase turns through all physical pages once in reading order for both parities", () => {
  for (let count = 1; count <= 100; count++) {
    for (const shifted of [false, true]) {
      const expected = Array.from({ length: count }, (_, i) => i);
      const groups = [];
      let position = 0;
      while (position !== null) {
        const group = spread(position, count, shifted);
        assert.equal(group[0], position);
        for (const anchor of group) assert.deepEqual(spread(anchor, count, shifted), group);
        groups.push(group);
        assert.ok(groups.length <= count);
        position = turn(position, count, shifted, 1);
      }
      assert.deepEqual(groups.flat(), expected);
      assert.equal(turn(groups[0][0], count, shifted, -1), null);
      for (let i = groups.length - 1; i > 0; i--) {
        for (const anchor of groups[i]) assert.equal(turn(anchor, count, shifted, -1), groups[i - 1][0]);
      }
    }
  }
});

test("browser preference keys are isolated per existing profile and exact book ID", () => {
  assert.notEqual(comicSpreadPreferenceKey("1", 10), comicSpreadPreferenceKey("1", 11));
  assert.notEqual(comicSpreadPreferenceKey("1", 10), comicSpreadPreferenceKey("2", 10));
  assert.notEqual(comicSpreadPreferenceKey("", 10), comicSpreadPreferenceKey("1", 10));
  assert.equal(comicSpreadPreferenceKey("wrong:1", 10), null);
  assert.equal(comicSpreadPreferenceKey("1", 0), null);
});

test("comic direction is optional, scoped separately per book and profile, and mirrors directional controls only", () => {
  assert.equal(comicReadingDirection(null), "ltr");
  assert.equal(comicReadingDirection("RTL"), "ltr");
  assert.equal(comicReadingDirection("rtl"), "rtl");
  assert.equal(comicDirectionalAction("previous", "rtl"), "next");
  assert.equal(comicDirectionalAction("next", "rtl"), "previous");
  assert.equal(comicDirectionalAction("next", "ltr"), "next");
  assert.notEqual(comicDirectionPreferenceKey("1", 7), comicSpreadPreferenceKey("1", 7));
  assert.notEqual(comicDirectionPreferenceKey("1", 7), comicDirectionPreferenceKey("2", 7));
  assert.notEqual(comicDirectionPreferenceKey("1", 7), comicDirectionPreferenceKey("1", 8));
  assert.equal(comicDirectionPreferenceKey("invalid", 7), null);
});
