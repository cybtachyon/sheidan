import { Note } from '../components/Note';

// Re-exported (not just type-imported) so the bundle root pulls
// the split Note component in: a type-only import would be
// erased by esbuild and the descriptor would be empty.
export { Note } from '../components/Note';

/**
 * CreateNote is the onDemand system for creating a note. It is a
 * thin entry: the split work lives in Note.create, whose synced:
 * block applies the optimistic update, whose server: block
 * derives the slug/EntityID (via the NoteSlug Go accelerator)
 * and persists, and whose client: block resets editing state.
 * The host invokes this with a fresh Note and the request's
 * title/body; the server bundle is what runs server-side.
 */
export async function CreateNote(note: Note, title: string, body: string): Promise<Note> {
  await note.create(title, body);
  return note;
}
