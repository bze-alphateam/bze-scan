import { describe, expect, it } from "vitest";

import {
  avatarIndex,
  formatAmount,
  formatDate,
  formatCount,
  formatDateTime,
  formatPct,
  formatTime,
  formatUsd,
  initials,
  ordinal,
  relativeTime,
  shortAddress,
  shortHash,
  shortOrderId,
} from "./format";

describe("formatAmount", () => {
  it("shifts by the exponent, groups thousands and trims trailing zeros", () => {
    expect(formatAmount("1234500000", 6, "BZE")).toBe("1,234.5 BZE");
    expect(formatAmount("1000000", 6, "BZE")).toBe("1 BZE");
    expect(formatAmount("1", 6, "BZE")).toBe("0.000001 BZE");
    expect(formatAmount("0", 6, "BZE")).toBe("0 BZE");
  });

  it("keeps at most `exponent` decimals", () => {
    expect(formatAmount("123", 0, "TKN")).toBe("123 TKN");
    expect(formatAmount("1234567891234", 6)).toBe("1,234,567.891234");
  });

  it("handles amounts beyond a double's precision", () => {
    expect(formatAmount("123456789012345678901234567", 18, "X")).toBe("123,456,789.012345678901234567 X");
  });

  it("shortens large values in compact form", () => {
    expect(formatAmount("14300000000000", 6, "BZE", { compact: true })).toBe("14.3M BZE");
    expect(formatAmount("2500000000", 6, "BZE", { compact: true })).toBe("2.5K BZE");
    expect(formatAmount("7000000000000000000", 6, "BZE", { compact: true })).toBe("7T BZE");
    expect(formatAmount("12345678", 6, "BZE", { compact: true })).toBe("12.34 BZE");
    expect(formatAmount("1234", 6, "BZE", { compact: true })).toBe("0.001234 BZE");
  });

  it("returns the input when it is not a number", () => {
    expect(formatAmount("abc", 6)).toBe("abc");
  });
});

describe("formatUsd", () => {
  it("uses two decimals and thousands separators", () => {
    expect(formatUsd("11.5")).toBe("≈ $11.50");
    expect(formatUsd(1234567.891)).toBe("≈ $1,234,567.89");
    expect(formatUsd(0)).toBe("≈ $0.00");
  });

  it("uses four significant digits under one cent", () => {
    expect(formatUsd("0.00123456")).toBe("≈ $0.001235");
    expect(formatUsd("0.009")).toBe("≈ $0.009");
  });
});

describe("formatPct and formatCount", () => {
  it("formats a percentage with one decimal", () => {
    expect(formatPct("12.34567")).toBe("12.3%");
    expect(formatPct(100)).toBe("100.0%");
    expect(formatPct("0.04")).toBe("0.0%");
  });

  it("trims a trailing .0 and rounds down on request", () => {
    expect(formatPct("5.00000", { trim: true })).toBe("5%");
    expect(formatPct("4.25", { trim: true })).toBe("4.3%");
    expect(formatPct("99.99", { trim: true })).toBe("100%");
    expect(formatPct("99.99", { trim: true, round: "down" })).toBe("99.9%");
    expect(formatPct("100.00000", { trim: true, round: "down" })).toBe("100%");
  });

  it("groups counts", () => {
    expect(formatCount(1234567)).toBe("1,234,567");
  });
});

describe("shortHash and shortAddress", () => {
  it("keeps the first and last four characters of a hash, upper case", () => {
    expect(shortHash("3f9a0000000000000000000000000000000000000000000000000000000c21e")).toBe("3F9A…C21E");
    expect(shortHash("abc")).toBe("ABC");
  });

  it("keeps the prefix, three characters and the last four of an address", () => {
    expect(shortAddress("bze1q8f7z6x5c4v3d2n0mlkjhgfdsapzxu4a")).toBe("bze1q8f…xu4a");
    expect(shortAddress("bzevaloper1acdefghjklmnpqrstuvwxyz0023")).toBe("bzevaloper1acd…0023");
    expect(shortAddress("bze1abcdefgh")).toBe("bze1abcdefgh");
  });
});

describe("shortOrderId", () => {
  it("keeps ids up to 8 characters and trims longer ones to the first character and the last 7", () => {
    expect(shortOrderId("1042")).toBe("1042");
    expect(shortOrderId("12345678")).toBe("12345678");
    expect(shortOrderId("123456789")).toBe("1…3456789");
    expect(shortOrderId("000000000000000006714623")).toBe("0…6714623");
  });
});

describe("times", () => {
  const now = new Date("2026-10-06T14:32:11Z");

  it("formats relative times", () => {
    expect(relativeTime("2026-10-06T14:31:59Z", now)).toBe("12 seconds ago");
    expect(relativeTime("2026-10-06T14:30:11Z", now)).toBe("2 minutes ago");
    expect(relativeTime("2026-10-06T11:32:11Z", now)).toBe("3 hours ago");
    expect(relativeTime("2026-10-04T14:32:11Z", now)).toBe("2 days ago");
    expect(relativeTime("2026-10-06T14:37:11Z", now)).toBe("in 5 minutes");
    expect(relativeTime(now, now)).toBe("just now");
  });

  it("formats absolute times in UTC", () => {
    expect(formatDateTime("2026-10-06T14:32:11Z")).toBe("Oct 6, 2026, 14:32:11 UTC");
    expect(formatDateTime("2026-01-09T03:04:05.678+02:00")).toBe("Jan 9, 2026, 01:04:05 UTC");
    expect(formatDateTime("2026-10-06T14:32:11Z", { seconds: false })).toBe("Oct 6, 2026, 14:32 UTC");
    expect(formatDateTime("not a date")).toBe("");
  });
});

describe("avatars", () => {
  it("takes initials from a moniker", () => {
    expect(initials("Thamar Node")).toBe("TN");
    expect(initials("cosmostation")).toBe("CO");
    expect(initials("  ")).toBe("?");
  });

  it("takes the two characters after an address prefix", () => {
    expect(initials("bze1q8f7z6x5c4v3d2n0m")).toBe("Q8");
    expect(initials("bzevaloper1xyzwv2t3")).toBe("XY");
  });

  it("derives a stable palette colour", () => {
    expect(avatarIndex("Thamar")).toBe(avatarIndex("Thamar"));
    expect(avatarIndex("Thamar")).not.toBe(avatarIndex("Thamas"));
    expect(avatarIndex("x")).toBeGreaterThanOrEqual(0);
    expect(avatarIndex("a very long moniker that overflows 👽")).toBeLessThan(8);
  });
});

describe("formatDate and ordinal", () => {
  it("formats a UTC date", () => {
    expect(formatDate("2026-10-27T23:59:59Z")).toBe("Oct 27, 2026");
    expect(formatDate("nope")).toBe("");
  });

  it("formats a UTC time of day, minutes only", () => {
    expect(formatTime("2026-11-28T22:39:47.442Z")).toBe("22:39 UTC");
    expect(formatTime("2026-11-28T03:05:59Z")).toBe("03:05 UTC");
    expect(formatTime("nope")).toBe("");
  });

  it("names positions", () => {
    expect([1, 2, 3, 4, 11, 12, 13, 21, 22, 103, 111].map(ordinal)).toEqual([
      "1st", "2nd", "3rd", "4th", "11th", "12th", "13th", "21st", "22nd", "103rd", "111th",
    ]);
  });
});
