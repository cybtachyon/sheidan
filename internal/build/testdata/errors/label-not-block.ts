import { Component, sync } from '@sheidan/core';

@Component({ schemaVersion: 1 })
export class NotBlock {
  @sync({ persist: true }) label: string = '';

  run() {
    synced: this.label = 'oops';
  }
}
