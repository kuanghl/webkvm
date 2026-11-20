/**
 * attachment.js — hand a server-side URL to the browser's download bar.
 *
 * The transfer results are cookie-authenticated attachments, so the
 * request has to be a plain navigation to that URL rather than a fetch:
 * the server streams the bytes with Content-Disposition and the browser
 * writes the file without the SPA ever holding it in memory.
 *
 * `suggestedName` (optional) pins the file name the browser offers;
 * leave it out to let the server's Content-Disposition win.
 */
export function openAttachment(url, suggestedName) {
  if (!url) return;
  const a = document.createElement('a');
  a.href = url;
  a.rel = 'noopener';
  if (suggestedName) a.download = suggestedName;
  document.body.appendChild(a);
  a.click();
  a.remove();
}
