import { expect, test } from "vitest";
import { ago, duration, money } from "./format";

test("formats durations, ages and money", () => {
  const now = Date.parse("2026-12-03T10:00:00Z");
  expect(ago("2026-12-03T09:59:18Z", now)).toBe("42s");
  expect(ago("2026-12-03T09:56:55Z", now)).toBe("3min 5s");
  expect(ago("2026-12-03T07:50:00Z", now)).toBe("2h 10min");
  expect(ago(null, now)).toBe("");
  expect(duration(5400)).toBe("5s");
  expect(duration(90000)).toBe("1min 30s");
  expect(money(1.5)).toBe("US$ 1.50");
});
