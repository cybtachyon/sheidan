import { Note } from '../components/Note';

// Re-exported so the bundle root pulls the split Note
// component in (a type-only import would be erased).
export { Note } from '../components/Note';

/**
 * UpdateNote is the onDemand system for editing a note. It
 * delegates to Note.update: optimistic synced: edit, server:
 * persist through the storage key derived at creation, and
 * client: editing reset. The host supplies the Note already
 * loaded with its entityId and storageKey.
 */
export async function UpdateNote(note: Note, title: string, body: string): Promise<Note> {
  await note.update(title, body);
  return note;
}
