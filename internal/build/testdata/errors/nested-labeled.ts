import { Component, sync } from '@sheidan/core';

@Component({ schemaVersion: 1 })
export class Nested {
  @sync({ persist: true }) label: string = '';

  run() {
    const helper = () => {
      synced: {
        this.label = 'nested';
      }
    };
    helper();
  }
}
