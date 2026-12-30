import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { cfg, mailCode, mailLink } from "./lib.mjs";

test("reads already decoded SMTP links without interpreting the token as quoted-printable", async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "opendesk-mail-links-"));
  const before = cfg.mailSink;
  cfg.mailSink = path.join(dir, "mail.jsonl");
  const link = `${cfg.app}/csat#t=AA0123456789abcdefghijklmnop&score=4`;
  try {
    fs.writeFileSync(cfg.mailSink, JSON.stringify({
      to: ["survey@customer.test"],
      data: `Content-Transfer-Encoding: quoted-printable\r\n\r\n${link}`,
    }) + "\n");
    assert.equal(await mailLink("/csat#t=", "survey@customer.test", 0), link);
  } finally {
    cfg.mailSink = before;
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("reads the code on its own line, not other six-digit numbers", async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "opendesk-mail-codes-"));
  const before = cfg.mailSink;
  cfg.mailSink = path.join(dir, "mail.jsonl");
  const mail = (code) => JSON.stringify({ to: ["new@customer.test"], data: `Subject: ${code} is your opendesk code\r\n\r\nRef 111111 here\r\n\r\n${code}\r\n\r\n<td color="#101010">` });
  try {
    fs.writeFileSync(cfg.mailSink, `${mail("482913")}\n${mail("057204")}\n`);
    assert.equal(await mailCode("new@customer.test", 0), "057204");
  } finally {
    cfg.mailSink = before;
    fs.rmSync(dir, { recursive: true, force: true });
  }
});
