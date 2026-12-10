import { http } from "@/services/api/request";

/** 一人付（opcpay）服务端能力快照。未开放的能力一律按不可用处理。 */
export type OpcpayCapabilities = {
    purchaseEntry: boolean;
    entitlementQuery: boolean;
    consumption: boolean;
    purchaseRequestQuery: boolean;
    transactionQuery: boolean;
    consumptionReversal: boolean;
};

export type OpcpayPlan = {
    skuId: string;
    planId: string;
    displayName: string;
    billingMode: "ONE_TIME" | "ONE_TIME_DURATION" | "QUANTITY" | string;
    price: string;
    currency: string;
    priceVersion: number;
    entitlementRule: "PERPETUAL" | "FIXED_DURATION" | "QUOTA" | string;
    durationPeriod?: "WEEK" | "MONTH" | "QUARTER" | "YEAR" | string;
    quotaUnit?: "COUNT" | "POINT" | string;
    quotaAmount?: number;
};

export type OpcpayProduct = {
    capabilityStatus: "NOT_CONFIGURED" | "CONFIGURING" | "PENDING" | "ACTION_REQUIRED" | "ENABLED" | "DISABLED" | "TERMINATED" | string;
    productName?: string;
    productIconUrl?: string;
    billingMode?: string;
    quotaUnit?: string;
    reasonMessage?: string;
    sellable: boolean;
    chargingOptions: OpcpayPlan[];
};

export type OpcpayAccess = {
    accessGranted: boolean;
    requiresConsumption: boolean;
    decision: "ALLOW" | "PURCHASE_REQUIRED" | "DENY" | string;
    reasonCode?: string;
    validFrom?: string;
    validUntil?: string;
    productName?: string;
    purchaseUrl?: string;
    quotaUnit?: "COUNT" | "POINT" | string;
    total?: number;
    used?: number;
    remaining?: number;
    asOfTime?: string;
};

export type OpcpayPurchase = {
    businessNo: string;
    actionId: string;
    skuId: string;
    planName?: string;
    price?: string;
    currency?: string;
    /** ready 只代表拿到支付链接，绝不代表已付款。 */
    status: "created" | "ready" | "failed" | "unknown" | string;
    purchaseUrl?: string;
    purchaseQrCode?: string;
    expireTime?: string;
    confirmed: boolean;
    quotaAmount?: number;
    creditedAt?: string;
    creditedMicrocredits?: number;
    message?: string;
    reasonCode?: string;
    transactionStatus?: "PAID" | "PENDING" | "REFUNDED" | "UNKNOWN" | string;
    transactionCheckedAt?: string;
    createdAt: string;
    updatedAt: string;
};

export type OpcpayConsumption = {
    businessNo: string;
    actionId: string;
    amount: number;
    reason: string;
    quotaUnit?: string;
    /** 只有 succeeded 且 confirmed=true 才算真正核销。 */
    status: "pending" | "succeeded" | "processing" | "failed" | "unknown" | string;
    confirmed: boolean;
    consumeStatus?: string;
    consumeOrderId?: string;
    remaining?: number;
    message?: string;
    reasonCode?: string;
    createdAt: string;
    updatedAt: string;
};

export type OpcpayOverview = {
    configured: boolean;
    message?: string;
    apiVersion?: string;
    limitations?: string[];
    capabilities: OpcpayCapabilities;
    product?: OpcpayProduct;
    access?: OpcpayAccess;
    purchases: OpcpayPurchase[];
    consumptions: OpcpayConsumption[];
};

export function getOpcpayOverview(signal?: AbortSignal) {
    return http.get<OpcpayOverview>("/opcpay/overview", { signal });
}

export function createOpcpayPurchase(input: { actionId: string; skuId: string }) {
    return http.post<OpcpayPurchase>("/opcpay/purchases", input);
}

export function getOpcpayPurchase(businessNo: string, signal?: AbortSignal) {
    return http.get<OpcpayPurchase>(`/opcpay/purchases/${encodeURIComponent(businessNo)}`, { signal });
}

export function queryOpcpayPurchase(businessNo: string) {
    return http.post<OpcpayPurchase>(`/opcpay/purchases/${encodeURIComponent(businessNo)}/query`);
}

export function getOpcpayConsumption(businessNo: string, signal?: AbortSignal) {
    return http.get<OpcpayConsumption>(`/opcpay/consumptions/${encodeURIComponent(businessNo)}`, { signal });
}

/** 套餐价格由上游以字符串给出，不做本地换算，只补货币符号。 */
export function formatOpcpayPrice(price: string, currency: string) {
    const symbol = currency === "CNY" ? "¥" : currency === "USD" ? "$" : `${currency} `;
    return `${symbol}${price}`;
}
