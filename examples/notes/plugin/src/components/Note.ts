import {
  Component,
  SheidanComponent,
  client,
  makeEntityIdForPlugin,
  server,
  sync,
} from '@sheidan/core';

// NOTE_REGION is the EntityID region this example writes under.
// It is fixed to "local" for the monolith default; a distributed
// deployment would parameterise it instead of hard-coding a
// datacentre region in the component.
export const NOTE_REGION = 'local';

// Host-provided globals, bound into Sobek runtimes before the
// server bundle runs (see the plugin README):
//   - NoteSlug is the Go accelerator in pkg/accel, bound via
//     vm.Set by the plugin's generated Register.
//   - noteHost is the host's persistence bridge. The server
//     bundle calls it; the client bundle never sees these calls
//     because the TASK-007 transform replaces server: blocks
//     with __sheidanRpc stubs. Declaring them here (declare
//     statements are erased by esbuild) documents the contract
//     without bundling a host implementation into the plugin.
declare function NoteSlug(title: string): string;

declare const noteHost: {
  persist(
    entityId: string,
    storageKey: string,
    fields: { title: string; body: string; updatedAt: string },
  ): void;
  remove(entityId: string, storageKey: string): void;
};

/**
 * Note is the unified notes component: one class split by the
 * TASK-007 transform into client and server bundles.
 *
 * @sync fields are SSR-hydrated and delta-synced through the
 * Pinia store. storageKey is @server only — it names the
 * server-side storage location and must never reach the client
 * bundle or the hydrated state. isEditing is @client only:
 * ephemeral UI state, stubbed during SSR and initialised on
 * mount.
 */
@Component({ schemaVersion: 1 })
export class Note extends SheidanComponent {
  @sync({ persist: true }) title: string = '';
  @sync({ persist: true }) body: string = '';
  @sync({ persist: true }) updatedAt: string = '';

  @server storageKey: string = '';

  @client isEditing: boolean = false;

  /** create sets the fields optimistically, then derives the
   * EntityID and storage key server-side and persists. */
  async create(title: string, body: string) {
    synced: {
      this.title = title;
      this.body = body;
      this.updatedAt = new Date().toISOString();
    }
    server: {
      const slug = NoteSlug(title);
      this.storageKey = `notes/${slug}`;
      this.setEntityId(makeEntityIdForPlugin('notes', NOTE_REGION, slug));
      noteHost.persist(this.entityId, this.storageKey, {
        title: this.title,
        body: this.body,
        updatedAt: this.updatedAt,
      });
    }
    client: {
      this.isEditing = false;
    }
  }

  /** update edits optimistically, then persists through the
   * storage key derived at creation (never re-derived). */
  async update(title: string, body: string) {
    synced: {
      this.title = title;
      this.body = body;
      this.updatedAt = new Date().toISOString();
    }
    server: {
      noteHost.persist(this.entityId, this.storageKey, {
        title: this.title,
        body: this.body,
        updatedAt: this.updatedAt,
      });
    }
    client: {
      this.isEditing = false;
    }
  }

  /** remove deletes server-side; the client only resets its
   * ephemeral editing state (the host drops the entity from
   * projections, which is what removes it from the UI). */
  async remove() {
    server: {
      noteHost.remove(this.entityId, this.storageKey);
    }
    client: {
      this.isEditing = false;
    }
  }

  /** beginEdit marks the note as being edited (client only). */
  beginEdit() {
    client: {
      this.isEditing = true;
    }
  }

  /** cancelEdit clears the editing flag without persisting. */
  cancelEdit() {
    client: {
      this.isEditing = false;
    }
  }

  /** label renders the display form of the note's title. */
  label(): string {
    return this.title;
  }
}
