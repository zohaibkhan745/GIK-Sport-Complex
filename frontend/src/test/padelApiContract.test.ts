import { afterEach, describe, expect, it, vi } from "vitest";
import { api } from "../api";

describe("Padel API client contract alignment (dto.go)", () => {
  const originalFetch = globalThis.fetch;

  afterEach(() => {
    globalThis.fetch = originalFetch;
    vi.restoreAllMocks();
  });

  it("sends camelCase facilityId query parameter in getPadelSlots", async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(
        JSON.stringify({
          date: "2026-11-20",
          facilityId: "fac-123",
          slots: [],
        }),
        {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }
      )
    );
    globalThis.fetch = fetchMock;

    await api.getPadelSlots("2026-11-20", "fac-123");

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/padel/slots?date=2026-11-20&facilityId=fac-123");
  });

  it("sends camelCase slotId and idempotencyKey in checkoutPadelSlot", async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ bookingId: "bk-1" }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      })
    );
    globalThis.fetch = fetchMock;

    await api.checkoutPadelSlot({
      slotId: "slot-1",
      idempotencyKey: "idem-1",
    });

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/padel/checkout");
    expect(JSON.parse(String(init?.body))).toEqual({
      slotId: "slot-1",
      idempotencyKey: "idem-1",
    });
  });

  it("sends camelCase GenerateSlotsRequest keys in generatePadelSlots", async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ slotsCreated: 15 }), {
        status: 201,
        headers: { "Content-Type": "application/json" },
      })
    );
    globalThis.fetch = fetchMock;

    await api.generatePadelSlots({
      facilityId: "fac-1",
      date: "2026-11-20",
      startHour: 8,
      endHour: 23,
      slotDurationMinutes: 60,
      pricePaisa: "100000",
    });

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/admin/padel/slots/generate");
    expect(JSON.parse(String(init?.body))).toEqual({
      facilityId: "fac-1",
      date: "2026-11-20",
      startHour: 8,
      endHour: 23,
      slotDurationMinutes: 60,
      pricePaisa: "100000",
    });
  });
});
