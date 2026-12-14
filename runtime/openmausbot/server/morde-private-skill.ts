import { createHash } from "node:crypto";
import { lstatSync, opendirSync } from "node:fs";
import { join } from "node:path";

import { SKILL_FILE_MAX_BYTES } from "../shared/skill-md.ts";
import { readNoFollow, SKILL_FOLDER_LIMITS, skillFilePathProblem, skillFolderDigest } from "./skill-folder.ts";
import { isSkillReferencePath, MAX_SKILL_REFERENCES, skillReferencesSha256, STAGED_SKILL_REFERENCE_MAX_BYTES } from "./skill-storage.ts";
import type { SkillManifestEntry } from "./skills.ts";

/**
 * Imported file digests cover only listed paths. In managed mode, a new file
 * beside them could also change what a reviewed skill reads. Validate the
 * entire tree before checking the normal content and executable-bit digests.
 */
export function managedSkillContentMatches(directory: string, entry: SkillManifestEntry): boolean {
  const files = new Set(entry.files);
  if (files.size !== (entry.files?.length ?? 0) || Boolean(files.size) !== Boolean(entry.filesSha256)) return false;
  if (files.has("SKILL.md") || (entry.referencesSha256 && files.size)) return false;
  const folders = new Set<string>();
  for (const path of files) {
    if (skillFilePathProblem(path)) return false;
    const parts = path.split("/");
    while (parts.length > 1) {
      parts.pop();
      folders.add(parts.join("/"));
    }
  }
  if (entry.referencesSha256) folders.add("references");
  files.add("SKILL.md");
  let bytes = 0;
  const references: Array<{ path: string; content: Buffer }> = [];
  function check(folder: string): boolean {
    const dir = opendirSync(join(directory, folder));
    try {
      for (let item = dir.readSync(); item; item = dir.readSync()) {
        const path = folder ? `${folder}/${item.name}` : item.name;
        if (item.isDirectory()) {
          if (!folders.delete(path) || !check(path)) return false;
          continue;
        }
        if (!item.isFile()) return false;
        const reference = Boolean(entry.referencesSha256) && isSkillReferencePath(path);
        if (reference) {
          if (references.length >= MAX_SKILL_REFERENCES) return false;
        } else if (!files.delete(path)) return false;
        const stat = lstatSync(join(directory, path));
        const limit = reference ? STAGED_SKILL_REFERENCE_MAX_BYTES : path === "SKILL.md" ? SKILL_FILE_MAX_BYTES : SKILL_FOLDER_LIMITS.fileBytes;
        if (!stat.isFile() || stat.nlink !== 1 || stat.size > limit) return false;
        bytes += stat.size;
        if (bytes > SKILL_FOLDER_LIMITS.bytes) return false;
        if (reference || path === "SKILL.md") {
          const content = readNoFollow(join(directory, path));
          if (!content) return false;
          if (reference) references.push({ path, content });
          else if (createHash("sha256").update(content).digest("hex") !== entry.sha256) return false;
        }
      }
      return true;
    } finally {
      dir.closeSync();
    }
  }
  if (!check("") || files.size || folders.size) return false;
  if (skillReferencesSha256(references) !== entry.referencesSha256) return false;
  return !entry.filesSha256 || skillFolderDigest(directory, entry.files ?? []) === entry.filesSha256;
}
