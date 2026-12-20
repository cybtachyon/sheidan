import { Component, sync, server, client } from '@sheidan/core';

@Component({ schemaVersion: 2 })
export class Note {
  @sync({ persist: true }) title: string = '';
  @sync({ persist: true }) body: string = '';
  @sync() viewCount: number = 0;
  @server rawInternalMemo: string = '';
  @client isEditing: boolean = false;

  rename(newTitle: string) {
    synced: {
      this.title = newTitle;
    }
    server: {
      auditLog.record(this.title, 'rename');
    }
    client: {
      this.isEditing = false;
    }
  }

  async touch() {
    server: {
      counters.increment('note.view');
      this.viewCount += 1;
    }
    synced: {
      this.viewCount += 0;
    }
  }

  describe() {
    return `${this.title}: ${this.body}`;
  }
}
