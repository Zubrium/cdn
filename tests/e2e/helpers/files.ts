import { createHash, randomUUID } from "node:crypto";
import { expect } from "@playwright/test";
import { adminWrite } from "./api";
import { idempotencyKey, type AdminSession } from "./target";

type AdminFileSession = Pick<AdminSession, "context" | "headers">;

export async function uploadPNGFixture({ context, headers }: AdminSession) {
  const name = `qa-${randomUUID()}.png`;
  return uploadFixture({ context, headers }, name, "image/png", pngFixtureBytes());
}

export async function uploadWOFF2Fixture({ context, headers }: AdminSession) {
  const name = `qa-${randomUUID()}.woff2`;
  const bytes = woff2FixtureBytes();
  return uploadFixture({ context, headers }, name, "font/woff2", bytes);
}

export function pngFixtureBytes(): Buffer {
  return Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+afo0AAAAASUVORK5CYII=", "base64");
}

export function woff2FixtureBytes(): Buffer {
  const bytes = Buffer.from("d09GMgABAAAAAAGsAAoAAAAABNwAAAFjAAEAAAAAAAAAAAAAAAAAAAAAAAAAAAAABmAAgXIKQEoBNgIkAwYLBgAEIAWDZgcmGycEAI7DdGsnyxTlnLD5YsTD11j6/u4GECyDiiVHOD5CxQjUEb6y5xuhS7Yd3+qz6NoFydjRB0aDNneKr+hP3Tz/e5AHn6KvNBubpkDgA/MsDDiQEk+XcISRxJ7qSdbVK0TnIHt5lJxOgtQoEAvU7OEGxrinjKpFHvcJEP9SBeMgIaNbFmO++I2yFniqVjFOFMp326GQQEFCEzoABYQodU01LaXp+rKxaMweKlTx8O1rqR8Wvvh+IBBsTan/us37Xx/5L/xZQW1Ze+JbWQLBrfxYOsF8BgkAQKQTDIGkToAEAIBm7wKEDgRI6nQIkI3oF6AYsCJAjSYHOKjV55QUpUGY9DjHSatnnG36wMWi77hGbzQ3tWZjMq/s39z5cfzcVv9aMu7zxhd0U+DkY1tnIQFn3rZSp/aYvDqwbzeY7DpwLJboDD6rSswQ2rJhwaz56KCo4J5w2PfqUlOkjRA6rQmnAQA=", "base64");
  expect(bytes.subarray(0, 4).toString("ascii")).toBe("wOF2");
  expect(bytes.readUInt32BE(8)).toBe(bytes.length);
  return bytes;
}

async function uploadFixture(
  { context, headers }: AdminFileSession,
  name: string,
  contentType: string,
  bytes: Buffer,
) {
  const digest = createHash("sha256").update(bytes).digest("hex");
  const begun = await adminWrite<{ id: string }>(context.request, headers, "POST", "/api/files/uploads", {
    body: { name, size: bytes.length, contentType, sha256: digest, groups: ["features"] },
    extraHeaders: { "Idempotency-Key": idempotencyKey(`upload-${name}`) },
  });
  expect(begun.status).toBe(201);
  const upload = `/api/files/uploads/${encodeURIComponent(begun.body.id)}`;
  const part = await context.request.put(`${upload}/parts/1`, {
    headers: { ...headers, "Content-Type": "application/octet-stream", "X-Content-SHA256": digest },
    data: bytes,
  });
  expect(part.status()).toBe(200);
  const committed = await adminWrite<{ id: string }>(context.request, headers, "POST", `${upload}/commit`);
  expect(committed.status).toBe(201);
  return { id: committed.body.id, name, bytes };
}
