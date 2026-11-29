import { createHash, randomUUID } from "node:crypto";
import { expect } from "@playwright/test";
import { adminWrite } from "./api";
import { idempotencyKey, type AdminSession } from "./target";

export async function uploadPNGFixture({ context, headers }: AdminSession) {
  const name = `qa-${randomUUID()}.png`;
  const bytes = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+afo0AAAAASUVORK5CYII=", "base64");
  const digest = createHash("sha256").update(bytes).digest("hex");
  const begun = await adminWrite<{ id: string }>(context.request, headers, "POST", "/api/files/uploads", {
    body: { name, size: bytes.length, contentType: "image/png", sha256: digest, groups: ["features"] },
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
