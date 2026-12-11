// Formatting helpers shared by the tree views; free of vscode so that they can be unit-tested.

/** formatSize formats a size in bytes in GiB (or MiB below 1 GiB), with at most one decimal. */
export function formatSize(bytes: number | undefined): string {
  if (!bytes || bytes <= 0) {
    return '';
  }
  const gib = bytes / 1024 ** 3;
  if (gib >= 1) {
    return `${trim(gib)} GiB`;
  }
  return `${trim(bytes / 1024 ** 2)} MiB`;
}

function trim(n: number): string {
  return (Math.round(n * 10) / 10).toString();
}

/** joinParts joins the non-empty parts of a description with a middle dot. */
export function joinParts(parts: Array<string | undefined | false>): string {
  return parts.filter((p): p is string => typeof p === 'string' && p !== '').join(' · ');
}
