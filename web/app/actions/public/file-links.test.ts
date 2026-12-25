import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  curlCommand,
  fileKind,
  fileLinkTarget,
  fileNameParts,
  filePreview,
} from "./file-links.ts";

const origin = "https://ent.example.com";
const token = "0123456789abcdef0123456789abcdef";

describe("fileLinkTarget", () => {
  it("recognises file links on the dashboard origin", () => {
    assert.deepEqual(
      fileLinkTarget(`${origin}/files/${token}/report%20v2.pdf`, origin),
      { token, name: "report v2.pdf", href: `/files/${token}/report%20v2.pdf` },
    );
  });

  it("ignores other origins, other paths and malformed tokens", () => {
    assert.equal(
      fileLinkTarget(`https://evil.example/files/${token}/a.txt`, origin),
      null,
    );
    assert.equal(fileLinkTarget(`${origin}/files/${token}`, origin), null);
    assert.equal(fileLinkTarget(`${origin}/files/xyz/a.txt`, origin), null);
    assert.equal(
      fileLinkTarget(`${origin}/files/${token}/a/b.txt`, origin),
      null,
    );
    assert.equal(
      fileLinkTarget(`${origin}/files/${token}/%E0%A4%A.txt`, origin),
      null,
    );
  });
});

describe("filePreview", () => {
  it("previews what browsers can show safely", () => {
    assert.equal(filePreview("image/png"), "image");
    assert.equal(filePreview("video/mp4"), "video");
    assert.equal(filePreview("audio/mpeg"), "audio");
    assert.equal(filePreview("text/plain; charset=utf-8"), "text");
    assert.equal(filePreview("application/json"), "text");
    assert.equal(filePreview("application/pdf"), "none");
    assert.equal(filePreview("application/zip"), "none");
    assert.equal(filePreview(undefined), "none");
  });
});

describe("fileKind", () => {
  it("names the file type for people", () => {
    assert.equal(
      fileKind({ name: "shot.png", contentType: "image/png" }),
      "PNG image",
    );
    assert.equal(
      fileKind({ name: "build.tar.gz", contentType: "application/gzip" }),
      "GZ file",
    );
    assert.equal(
      fileKind({ name: "Makefile", contentType: "text/plain" }),
      "Text file",
    );
    assert.equal(
      fileKind({ name: "blob", contentType: "application/octet-stream" }),
      "File",
    );
  });
});

describe("curlCommand", () => {
  it("keeps the server file name and fails on errors", () => {
    assert.equal(
      curlCommand(`${origin}/files/${token}/a.txt`),
      `curl -fLOJ ${origin}/files/${token}/a.txt`,
    );
  });
});

describe("fileNameParts", () => {
  it("keeps short names whole", () => {
    assert.deepEqual(fileNameParts("report.pdf"), ["report.pdf", ""]);
  });

  it("keeps the end of a long name, extension included, apart from the part that may be cut", () => {
    assert.deepEqual(
      fileNameParts("quarterly-report-for-the-board-2026-q4-final-v2.csv"),
      ["quarterly-report-for-the-board-2026-q4-", "final-v2.csv"],
    );
  });

  it("keeps a long extension whole", () => {
    assert.deepEqual(
      fileNameParts("a-very-long-backup-name-from-last-night.backup-archive"),
      ["a-very-long-backup-name-from-last-night", ".backup-archive"],
    );
  });
});
