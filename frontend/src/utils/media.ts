// Classifies a media URL attached to a published item so it can be shown as a
// photo, an uploaded/hosted video file, or an embedded YouTube video.

export type MediaKind = "image" | "video" | "youtube";

export interface MediaItem {
  kind: MediaKind;
  url: string;
  youtubeId?: string;
}

const VIDEO_EXTENSION = /\.(mp4|webm|ogv|mov|m4v)$/i;

/** Returns the 11-character YouTube video id, or null if this is not a YouTube link. */
export function getYouTubeId(rawUrl: string): string | null {
  let parsed: URL;
  try {
    parsed = new URL(rawUrl);
  } catch {
    return null;
  }
  if (parsed.protocol !== "https:" && parsed.protocol !== "http:") return null;

  const host = parsed.hostname.replace(/^www\./, "").replace(/^m\./, "");
  let id: string | null = null;

  if (host === "youtu.be") {
    id = parsed.pathname.split("/")[1] ?? null;
  } else if (host === "youtube.com" || host === "youtube-nocookie.com") {
    if (parsed.pathname === "/watch") {
      id = parsed.searchParams.get("v");
    } else {
      const match = parsed.pathname.match(/^\/(embed|shorts|live)\/([^/]+)/);
      id = match ? match[2] : null;
    }
  }

  return id && /^[\w-]{11}$/.test(id) ? id : null;
}

export function classifyMedia(url: string): MediaItem {
  const youtubeId = getYouTubeId(url);
  if (youtubeId) return { kind: "youtube", url, youtubeId };

  let path = url;
  try {
    path = new URL(url, window.location.origin).pathname;
  } catch {
    // keep the raw string
  }
  if (VIDEO_EXTENSION.test(path)) return { kind: "video", url };

  return { kind: "image", url };
}
