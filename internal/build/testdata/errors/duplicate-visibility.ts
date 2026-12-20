import { Component, sync, server } from '@sheidan/core';

@Component({ schemaVersion: 1 })
export class Duplicated {
  @sync({ persist: true })
  @server both: string = '';
}
