class DeviceConnection {
    constructor({ sn, ws, logger }) {
        this.sn = sn;
        this.ws = ws;
        this.logger = logger;
        this.pending = null;
        this.queue = Promise.resolve();
    }

    async sendCommand(command, expectedRet = command.cmd, timeoutMs = 8000) {
        const run = () => this.#sendCommandInternal(command, expectedRet, timeoutMs);
        this.queue = this.queue.then(run, run);
        return this.queue;
    }

    cancelPending(reason = `Device ${this.sn} connection closed`) {
        if (!this.pending) return;
        this.pending.reject(new Error(reason));
    }

    #sendCommandInternal(command, expectedRet, timeoutMs) {
        if (this.ws.readyState !== this.ws.OPEN) {
            throw new Error(`Device ${this.sn} is not connected`);
        }
        if (this.pending) {
            throw new Error(`Device ${this.sn} already has a pending command`);
        }

        return new Promise((resolve, reject) => {
            const timer = setTimeout(() => {
                this.pending = null;
                reject(new Error(`Timeout waiting for ${expectedRet} from ${this.sn}`));
            }, timeoutMs);

            this.pending = {
                expectedRet,
                expectedEnrollId: command.enrollid ?? null,
                resolve: (payload) => {
                    clearTimeout(timer);
                    this.pending = null;
                    resolve(payload);
                },
                reject: (error) => {
                    clearTimeout(timer);
                    this.pending = null;
                    reject(error);
                },
            };

            const serialized = JSON.stringify(command);
            this.logger.debug("Send command to device", { sn: this.sn, command });
            this.ws.send(serialized);
        });
    }

    maybeResolve(payload) {
        if (!this.pending) return false;
        if (payload.ret !== this.pending.expectedRet) return false;
        if (this.pending.expectedEnrollId !== null && payload.enrollid !== undefined && Number(payload.enrollid) !== Number(this.pending.expectedEnrollId)) {
            return false;
        }
        this.pending.resolve(payload);
        return true;
    }
}

class DeviceRegistry {
    constructor({ logger }) {
        this.logger = logger;
        this.connections = new Map();
    }

    register(sn, ws) {
        const existing = this.connections.get(sn);
        if (existing) {
            existing.cancelPending(`Device ${sn} re-registered`);
        }

        const connection = new DeviceConnection({ sn, ws, logger: this.logger });
        this.connections.set(sn, connection);
        return connection;
    }

    unregister(sn) {
        const connection = this.connections.get(sn);
        if (connection) {
            connection.cancelPending(`Device ${sn} disconnected`);
        }
        this.connections.delete(sn);
    }

    get(sn) {
        return this.connections.get(sn) ?? null;
    }

    list() {
        return Array.from(this.connections.values());
    }
}

module.exports = { DeviceRegistry };
