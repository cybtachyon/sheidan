import { Note } from '../components/Note';

// Re-exported so the bundle root pulls the split Note
// component in (a type-only import would be erased).
export { Note } from '../components/Note';

/**
 * DeleteNote is the onDemand system for deleting a note. It
 * delegates to Note.remove: a server: delete through the
 * host's persistence bridge and a client: editing reset.
 * The host supplies the Note already loaded with its entityId
 * and storageKey.
 */
export async function DeleteNote(note: Note): Promise<void> {
  await note.remove();
}
