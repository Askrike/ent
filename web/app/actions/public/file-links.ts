import { cliQuote } from "./format.ts";
import type { FileLink } from "./types.ts";

const filePath = /^\/files\/([0-9a-f]{32})\/([^/]+)$/;

export interface FileLinkTarget {
  token: string;
  name: string;
  href: string;
}

export function fileLinkTarget(
  href: string,
  origin: string,
): FileLinkTarget | null {
  let url: URL;
  try {
    url = new URL(href, origin);
  } catch {
    return null;
  }
  if (url.origin !== origin) return null;
  let match = filePath.exec(url.pathname);
  if (!match) return null;
  try {
    return {
      token: match[1],
      name: decodeURIComponent(match[2]),
      href: url.pathname,
    };
  } catch {
    return null;
  }
}

export type FilePreview = "image" | "video" | "audio" | "text" | "none";

const imageTypes = new Set([
  "image/png",
  "image/jpeg",
  "image/gif",
  "image/webp",
  "image/avif",
  "image/svg+xml",
  "image/bmp",
]);
const videoTypes = new Set([
  "video/mp4",
  "video/webm",
  "video/ogg",
  "video/quicktime",
]);

export function baseType(contentType: string | undefined) {
  return (contentType ?? "").split(";")[0].trim().toLowerCase();
}

export function isTextual(contentType: string | undefined) {
  let kind = baseType(contentType);
  return (
    kind.startsWith("text/") ||
    kind.endsWith("json") ||
    kind.endsWith("xml") ||
    kind.endsWith("javascript") ||
    kind.endsWith("yaml") ||
    kind.endsWith("toml")
  );
}

export function filePreview(contentType: string | undefined): FilePreview {
  let kind = baseType(contentType);
  if (imageTypes.has(kind)) return "image";
  if (videoTypes.has(kind)) return "video";
  if (kind.startsWith("audio/")) return "audio";
  if (isTextual(kind)) return "text";
  return "none";
}

export function fileExtension(name: string) {
  let dot = name.lastIndexOf(".");
  return dot > 0 && dot < name.length - 1
    ? name
        .slice(dot + 1)
        .toUpperCase()
        .slice(0, 5)
    : "";
}

const fileNameEndLength = 12;

export function fileNameParts(name: string): [string, string] {
  let chars = [...name];
  if (chars.length <= fileNameEndLength * 2) return [name, ""];
  let dot = name.lastIndexOf(".");
  let extensionLength = dot > 0 ? [...name.slice(dot)].length : 0;
  let endLength = Math.max(fileNameEndLength, Math.min(extensionLength, 24));
  return [
    chars.slice(0, -endLength).join(""),
    chars.slice(-endLength).join(""),
  ];
}

export function fileKind(file: Pick<FileLink, "name" | "contentType">) {
  let extension = fileExtension(file.name);
  let preview = filePreview(file.contentType);
  if (preview === "image") return extension ? `${extension} image` : "Image";
  if (preview === "video") return extension ? `${extension} video` : "Video";
  if (preview === "audio") return extension ? `${extension} audio` : "Audio";
  if (extension) return `${extension} file`;
  return preview === "text" ? "Text file" : "File";
}

export function downloadHref(href: string) {
  return `${href}?download`;
}

export function curlCommand(url: string) {
  return `curl -fLOJ ${cliQuote(url)}`;
}

export const textPreviewBytes = 64 * 1024;

const lookups = new Map<
  string,
  { at: number; file: Promise<FileLink | null> }
>();
const lookupTtlMs = 30000;

export function lookUpFile(token: string) {
  let cached = lookups.get(token);
  if (cached && Date.now() - cached.at < lookupTtlMs) return cached.file;
  let file = fetch(`/api/v1/files/${encodeURIComponent(token)}`, {
    credentials: "same-origin",
    headers: { Accept: "application/json" },
  })
    .then((response) =>
      response.ok ? (response.json() as Promise<FileLink>) : null,
    )
    .catch(() => null);
  lookups.set(token, { at: Date.now(), file });
  return file;
}
