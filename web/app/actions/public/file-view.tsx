import { clientEntry, on } from "remix/component";
import type { Handle } from "remix/component";

import {
  curlCommand,
  downloadHref,
  fileExtension,
  fileKind,
  filePreview,
  textPreviewBytes,
} from "./file-links.ts";
import { timeAgo, timeUntil } from "./format.ts";
import { Icon } from "./icons.tsx";
import { formatBytes } from "./session-images.tsx";
import type { FileLink } from "./types.ts";
import { CodeBlock, CopyButton, Spinner } from "./ui.tsx";

type TextPreview =
  | { state: "loading" }
  | { state: "shown"; text: string; truncated: boolean }
  | { state: "unavailable" };

function looksBinary(text: string) {
  return text.includes("\u0000");
}

export const FileView = clientEntry(
  import.meta.url,
  function FileView(handle: Handle<{ href: string; file: FileLink }>) {
    let preview =
      handle.props.file.state === "ready"
        ? filePreview(handle.props.file.contentType)
        : "none";
    let text: TextPreview = { state: "loading" };
    let mediaFailed = false;

    if (preview === "text") {
      handle.queueTask(async () => {
        try {
          let response = await fetch(handle.props.href, {
            headers: { Range: `bytes=0-${textPreviewBytes - 1}` },
            signal: handle.signal,
          });
          if (!response.ok) throw new Error(String(response.status));
          let body = await response.text();
          text = looksBinary(body)
            ? { state: "unavailable" }
            : {
                state: "shown",
                text: body,
                truncated: handle.props.file.size > textPreviewBytes,
              };
        } catch {
          if (handle.signal.aborted) return;
          text = { state: "unavailable" };
        }
        handle.update();
      });
    }

    function failMedia() {
      mediaFailed = true;
      handle.update();
    }

    function placeholder() {
      let { file } = handle.props;
      let extension = fileExtension(file.name);
      return (
        <div class="file-placeholder">
          <span class="file-placeholder-icon">
            <Icon name="file" size={56} />
            {extension && <span class="file-placeholder-ext">{extension}</span>}
          </span>
        </div>
      );
    }

    function renderPreview() {
      let { href, file } = handle.props;
      if (file.state === "stopped") {
        return (
          <div class="file-notice">
            <Icon name="pause" size={18} />
            <div>
              <strong>The sandbox {file.sandboxName} is stopped.</strong>
              <p>
                The file lives inside it. Start the sandbox from the Ent
                dashboard, then reload this page.
              </p>
            </div>
          </div>
        );
      }
      if (file.state === "missing") {
        return (
          <div class="file-notice">
            <Icon name="alert" size={18} />
            <div>
              <strong>This file is no longer in the sandbox.</strong>
              <p>
                It was moved or deleted after the link was made. Ask Claude for
                a new link.
              </p>
            </div>
          </div>
        );
      }
      if (mediaFailed) return placeholder();
      if (preview === "image")
        return (
          <img
            class="file-media"
            src={href}
            alt={file.name}
            mix={on("error", failMedia)}
          />
        );
      if (preview === "video")
        return (
          <video
            class="file-media"
            src={href}
            controls
            playsInline
            preload="metadata"
            mix={on("error", failMedia)}
          />
        );
      if (preview === "audio") {
        return (
          <div class="file-audio">
            {placeholder()}
            <audio
              src={href}
              controls
              preload="metadata"
              mix={on("error", failMedia)}
            />
          </div>
        );
      }
      if (preview === "text") {
        if (text.state === "loading") {
          return (
            <div class="file-placeholder">
              <Spinner size={18} />
            </div>
          );
        }
        if (text.state === "unavailable") return placeholder();
        return (
          <div class="file-text">
            <pre>{text.text}</pre>
            {text.truncated && (
              <span class="file-text-more">
                Showing the first {formatBytes(textPreviewBytes)}. Download the
                file for the rest.
              </span>
            )}
          </div>
        );
      }
      return placeholder();
    }

    return () => {
      let { href, file } = handle.props;
      let now = Date.now();
      let ready = file.state === "ready";
      let details = ready
        ? [
            formatBytes(file.size),
            fileKind(file),
            file.modifiedAt ? `modified ${timeAgo(file.modifiedAt, now)}` : "",
          ]
            .filter(Boolean)
            .join(" · ")
        : fileKind(file);
      return (
        <div class="file-page">
          <div class="file-preview" data-kind={ready ? preview : file.state}>
            {renderPreview()}
          </div>
          <div class="file-head">
            <div class="file-title">
              <h1>{file.name}</h1>
              <p class="file-meta">{details}</p>
            </div>
            <div class="file-actions">
              {ready ? (
                <a
                  class="btn btn-primary"
                  href={downloadHref(href)}
                  download={file.name}
                >
                  <Icon name="download" size={16} />
                  Download
                </a>
              ) : (
                <button type="button" class="btn btn-primary" disabled>
                  <Icon name="download" size={16} />
                  Download
                </button>
              )}
              <CopyButton value={file.url} label="Copy link" />
            </div>
          </div>
          <section class="file-terminal" aria-label="Download from a terminal">
            <h2>From a terminal</h2>
            <CodeBlock code={curlCommand(file.url)} wrap />
          </section>
          <p class="file-foot">
            <Icon name="sandbox" size={13} />
            <span>
              From the sandbox <span class="mono">{file.sandboxName}</span>.
              Anyone with this link can download the file until it expires{" "}
              {timeUntil(file.expiresAt, now)}.
            </span>
          </p>
        </div>
      );
    };
  },
);
