import { Component, sync } from '@sheidan/core';

@Component({ schemaVersion: 1 })
export class Hidden {
  @sync({ persist: true }) private secret: string = '';

  reveal() {
    return this.secret;
  }
}
