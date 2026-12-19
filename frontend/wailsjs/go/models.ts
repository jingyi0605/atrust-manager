export namespace backend {
	
	export class AppInfo {
	    zjuConnectPath: string;
	    version: string;
	    portRangeStart: number;
	
	    static createFrom(source: any = {}) {
	        return new AppInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.zjuConnectPath = source["zjuConnectPath"];
	        this.version = source["version"];
	        this.portRangeStart = source["portRangeStart"];
	    }
	}
	export class AuthInfoItem {
	    loginDomain: string;
	    authType: string;
	    authName: string;
	    loginUrl: string;
	
	    static createFrom(source: any = {}) {
	        return new AuthInfoItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.loginDomain = source["loginDomain"];
	        this.authType = source["authType"];
	        this.authName = source["authName"];
	        this.loginUrl = source["loginUrl"];
	    }
	}
	export class AuthInfoResult {
	    domains: string[];
	    items: AuthInfoItem[];
	
	    static createFrom(source: any = {}) {
	        return new AuthInfoResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.domains = source["domains"];
	        this.items = this.convertValues(source["items"], AuthInfoItem);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class CaptchaImage {
	    seq: number;
	    mime: string;
	    base64: string;
	    width: number;
	    height: number;
	
	    static createFrom(source: any = {}) {
	        return new CaptchaImage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.seq = source["seq"];
	        this.mime = source["mime"];
	        this.base64 = source["base64"];
	        this.width = source["width"];
	        this.height = source["height"];
	    }
	}
	export class RouteView {
	    type: string;
	    target: string;
	    portMin: number;
	    portMax: number;
	    protocol: string;
	    conflict: boolean;
	    conflictWith?: string[];
	
	    static createFrom(source: any = {}) {
	        return new RouteView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.type = source["type"];
	        this.target = source["target"];
	        this.portMin = source["portMin"];
	        this.portMax = source["portMax"];
	        this.protocol = source["protocol"];
	        this.conflict = source["conflict"];
	        this.conflictWith = source["conflictWith"];
	    }
	}
	export class NodeRoutes {
	    id: string;
	    name: string;
	    host: string;
	    phase: string;
	    routes: RouteView[];
	    conflictCount: number;
	
	    static createFrom(source: any = {}) {
	        return new NodeRoutes(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.host = source["host"];
	        this.phase = source["phase"];
	        this.routes = this.convertValues(source["routes"], RouteView);
	        this.conflictCount = source["conflictCount"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ResourceItem {
	    id: string;
	    nodeId: string;
	    nodeName: string;
	    kind: string;
	    target: string;
	    host: string;
	    protocol: string;
	    portMin: number;
	    portMax: number;
	    scheme: string;
	    url: string;
	    openable: boolean;
	    note: string;
	
	    static createFrom(source: any = {}) {
	        return new ResourceItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.nodeId = source["nodeId"];
	        this.nodeName = source["nodeName"];
	        this.kind = source["kind"];
	        this.target = source["target"];
	        this.host = source["host"];
	        this.protocol = source["protocol"];
	        this.portMin = source["portMin"];
	        this.portMax = source["portMax"];
	        this.scheme = source["scheme"];
	        this.url = source["url"];
	        this.openable = source["openable"];
	        this.note = source["note"];
	    }
	}
	
	export class RuntimeState {
	    id: string;
	    phase: string;
	    message: string;
	    virtualIp: string;
	    socksOnline: boolean;
	    httpOnline: boolean;
	    routes: string[];
	    uptimeSec: number;
	    captchaSeq: number;
	    node: string;
	    smsSkipAvailable: boolean;
	
	    static createFrom(source: any = {}) {
	        return new RuntimeState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.phase = source["phase"];
	        this.message = source["message"];
	        this.virtualIp = source["virtualIp"];
	        this.socksOnline = source["socksOnline"];
	        this.httpOnline = source["httpOnline"];
	        this.routes = source["routes"];
	        this.uptimeSec = source["uptimeSec"];
	        this.captchaSeq = source["captchaSeq"];
	        this.node = source["node"];
	        this.smsSkipAvailable = source["smsSkipAvailable"];
	    }
	}
	export class ServerConfig {
	    id: string;
	    name: string;
	    host: string;
	    port: number;
	    loginDomain: string;
	    authType: string;
	    loginMode: string;
	    username: string;
	    password: string;
	    totpSecret: string;
	    phone: string;
	    socksPort: number;
	    httpPort: number;
	    autoConnect: boolean;
	    keepAliveUrl: string;
	    enabled: boolean;
	    autoReconnect: boolean;
	    reconnectDelaySec: number;
	    maxReconnectAttempts: number;
	
	    static createFrom(source: any = {}) {
	        return new ServerConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.loginDomain = source["loginDomain"];
	        this.authType = source["authType"];
	        this.loginMode = source["loginMode"];
	        this.username = source["username"];
	        this.password = source["password"];
	        this.totpSecret = source["totpSecret"];
	        this.phone = source["phone"];
	        this.socksPort = source["socksPort"];
	        this.httpPort = source["httpPort"];
	        this.autoConnect = source["autoConnect"];
	        this.keepAliveUrl = source["keepAliveUrl"];
	        this.enabled = source["enabled"];
	        this.autoReconnect = source["autoReconnect"];
	        this.reconnectDelaySec = source["reconnectDelaySec"];
	        this.maxReconnectAttempts = source["maxReconnectAttempts"];
	    }
	}
	export class TestRequest {
	    kind: string;
	    target: string;
	    serverId: string;
	    port: number;
	    timeout: number;
	    insecure: boolean;
	
	    static createFrom(source: any = {}) {
	        return new TestRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.target = source["target"];
	        this.serverId = source["serverId"];
	        this.port = source["port"];
	        this.timeout = source["timeout"];
	        this.insecure = source["insecure"];
	    }
	}
	export class TestResult {
	    target: string;
	    success: boolean;
	    elapsedMs: number;
	    detail: string;
	    raw: string;
	    viaHost: string;
	    viaNode: string;
	    server: string;
	    steps: string[];
	
	    static createFrom(source: any = {}) {
	        return new TestResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.target = source["target"];
	        this.success = source["success"];
	        this.elapsedMs = source["elapsedMs"];
	        this.detail = source["detail"];
	        this.raw = source["raw"];
	        this.viaHost = source["viaHost"];
	        this.viaNode = source["viaNode"];
	        this.server = source["server"];
	        this.steps = source["steps"];
	    }
	}
	export class View {
	    config: ServerConfig;
	    runtime: RuntimeState;
	
	    static createFrom(source: any = {}) {
	        return new View(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.config = this.convertValues(source["config"], ServerConfig);
	        this.runtime = this.convertValues(source["runtime"], RuntimeState);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class WorkbenchNode {
	    id: string;
	    name: string;
	    host: string;
	    phase: string;
	    virtualIp: string;
	    resourceCount: number;
	    openableCount: number;
	
	    static createFrom(source: any = {}) {
	        return new WorkbenchNode(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.host = source["host"];
	        this.phase = source["phase"];
	        this.virtualIp = source["virtualIp"];
	        this.resourceCount = source["resourceCount"];
	        this.openableCount = source["openableCount"];
	    }
	}
	export class WorkbenchView {
	    nodes: WorkbenchNode[];
	    resources: ResourceItem[];
	    connectingCount: number;
	    configuredCount: number;
	    generatedAt: number;
	
	    static createFrom(source: any = {}) {
	        return new WorkbenchView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.nodes = this.convertValues(source["nodes"], WorkbenchNode);
	        this.resources = this.convertValues(source["resources"], ResourceItem);
	        this.connectingCount = source["connectingCount"];
	        this.configuredCount = source["configuredCount"];
	        this.generatedAt = source["generatedAt"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

