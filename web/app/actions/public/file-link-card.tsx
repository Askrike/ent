import { on } from "remix/component";
import type { Handle } from "remix/component";

import {
  downloadHref,
  fileExtension,
  fileKind,
  fileNameParts,
  filePreview,
  lookUpFile,
  type FileLinkTarget,
} from "./file-links.ts";
import { Icon } from "./icons.tsx";
import { formatBytes } from "./session-images.tsx";
import { slowAfterMs } from "./ui.tsx";
import type { FileLink } from "./types.ts";

const inlineImageLimit = 15 * 1024 * 1024;
const imageName = /\.(png|jpe?g|gif|webp|avif|svg|bmp)$/i;

function fileStatus(file: FileLink | null | undefined, slow: boolean) {
  if (file === undefined) return slow ? "Checking file…" : "\u00a0";
  if (file === null) return "Link expired or not found";
  if (file.state === "stopped") return `Sandbox ${file.sandboxName} is stopped`;
  if (file.state === "missing") return "No longer in the sandbox";
  return `${formatBytes(file.size)} · ${fileKind(file)}`;
}

export function FileLinkCard(handle: Handle<{ target: FileLinkTarget }>) {
  let file: FileLink | null | undefined;
  let lookedUp = "";
  let imageFailed = false;
  let slow = false;

  function lookUp() {
    let { token } = handle.props.target;
    if (lookedUp === token) return;
    lookedUp = token;
    let slowTimer = setTimeout(() => {
      if (handle.signal.aborted || lookedUp !== token) return;
      slow = true;
      handle.update();
    }, slowAfterMs);
    lookUpFile(token).then((found) => {
      clearTimeout(slowTimer);
      if (handle.signal.aborted || lookedUp !== token) return;
      file = found;
      handle.update();
    });
  }

  return () => {
    let { target } = handle.props;
    handle.queueTask(lookUp);
    let name = file?.name ?? target.name;
    let ready = file?.state === "ready";
    let showImage =
      ready &&
      filePreview(file?.contentType) === "image" &&
      (file?.size ?? 0) <= inlineImageLimit &&
      !imageFailed;
    let awaitingImage = file === undefined && imageName.test(name);
    let extension = fileExtension(name);
    let [nameStart, nameEnd] = fileNameParts(name);
    return (
      <span
        class="file-card"
        data-state={file ? file.state : file === null ? "gone" : "loading"}
      >
        {awaitingImage && <span class="file-card-image" aria-hidden="true" />}
        {showImage && (
          <a
            class="file-card-image"
            href={target.href}
            target="_blank"
            rel="noopener"
            aria-label={`Preview ${name}`}
          >
            <img
              src={target.href}
              alt=""
              loading="lazy"
              mix={on("error", () => {
                imageFailed = true;
                handle.update();
              })}
            />
          </a>
        )}
        <span class="file-card-row">
          <a
            class="file-card-main"
            href={target.href}
            target="_blank"
            rel="noopener"
            title="Open the file’s page: preview, download and terminal command"
          >
            <span class="file-card-icon">
              <Icon name="file" size={20} />
              {extension && <span class="file-card-ext">{extension}</span>}
            </span>
            <span class="file-card-text">
              <span class="file-card-name" title={nameEnd ? name : undefined}>
                <span class="file-card-name-start">{nameStart}</span>
                {nameEnd && <span class="file-card-name-end">{nameEnd}</span>}
              </span>
              <span class="file-card-meta">{fileStatus(file, slow)}</span>
            </span>
          </a>
          {ready && (
            <a
              class="icon-btn file-card-download"
              href={downloadHref(target.href)}
              download={name}
              aria-label={`Download ${name}`}
              title="Download"
            >
              <Icon name="download" size={16} />
            </a>
          )}
        </span>
      </span>
    );
  };
}
