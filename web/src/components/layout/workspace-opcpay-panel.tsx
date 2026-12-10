import { App, Button, Skeleton, Tag } from "antd";
import type { TFunction } from "i18next";
import { BadgeCheck, CircleAlert, Clock3, ExternalLink, Loader2, QrCode, ReceiptText, RefreshCw, ShieldCheck, Sparkles, WalletCards } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { currentLocale } from "@/i18n";
import { ApiError } from "@/services/api/request";
import {
    createOpcpayPurchase,
    formatOpcpayPrice,
    getOpcpayOverview,
    getOpcpayPurchase,
    type OpcpayAccess,
    type OpcpayConsumption,
    type OpcpayOverview,
    type OpcpayPlan,
    type OpcpayProduct,
    type OpcpayPurchase,
} from "@/services/api/opcpay";

import "./workspace-opcpay-panel.css";

const POLL_INTERVAL_MS = 15000;
const POLL_MAX_ATTEMPTS = 45;

function newActionId() {
    if (typeof crypto !== "undefined" && "randomUUID" in crypto) return crypto.randomUUID();
    return `opc-${Date.now()}-${Math.random().toString(16).slice(2, 10)}`;
}

function formatTime(value?: string) {
    if (!value) return "";
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return value;
    return new Intl.DateTimeFormat(currentLocale(), { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" }).format(date);
}

function qrSource(value?: string) {
    if (!value) return "";
    if (value.startsWith("data:image") || value.startsWith("https://") || value.startsWith("http://")) return value;
    if (value.length > 120) return `data:image/png;base64,${value}`;
    return "";
}

function isPurchaseExpired(purchase: OpcpayPurchase | null) {
    if (!purchase || purchase.transactionStatus === "PAID" || !purchase.expireTime) return false;
    const expiresAt = new Date(purchase.expireTime).getTime();
    return Number.isFinite(expiresAt) && expiresAt <= Date.now();
}

function purchaseTone(purchase: OpcpayPurchase) {
    if (purchase.transactionStatus === "PAID") return "is-ok";
    if (purchase.status === "failed" || purchase.transactionStatus === "REFUNDED") return "is-bad";
    if (isPurchaseExpired(purchase) || purchase.status === "unknown" || purchase.transactionStatus === "UNKNOWN") return "is-warn";
    return "is-muted";
}

function consumptionTone(item: OpcpayConsumption) {
    if (item.status === "succeeded" && item.confirmed) return "is-ok";
    if (item.status === "failed") return "is-bad";
    if (item.status === "unknown" || item.status === "processing" || item.status === "pending") return "is-warn";
    return "is-muted";
}

export function WorkspaceOpcpayPanel({ active }: { active: boolean }) {
    const { t } = useTranslation();
    const { message } = App.useApp();
    const [overview, setOverview] = useState<OpcpayOverview | null>(null);
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState("");
    const [selectedSku, setSelectedSku] = useState("");
    const [creating, setCreating] = useState(false);
    const [purchase, setPurchase] = useState<OpcpayPurchase | null>(null);
    const [polling, setPolling] = useState(false);
    const pollTimer = useRef<number | null>(null);
    const pollAttempts = useRef(0);
    const openedBusinessNo = useRef("");
    const requestSequence = useRef(0);
    const pendingAction = useRef<{ skuId: string; actionId: string } | null>(null);
    const buyingRef = useRef(false);

    const stopPolling = useCallback(() => {
        if (pollTimer.current !== null) {
            window.clearInterval(pollTimer.current);
            pollTimer.current = null;
        }
        setPolling(false);
    }, []);

    const load = useCallback(
        async (silent = false) => {
            const sequence = ++requestSequence.current;
            if (!silent) setLoading(true);
            setError("");
            try {
                const result = await getOpcpayOverview();
                if (sequence !== requestSequence.current) return;
                setOverview(result);
                setSelectedSku((current) => {
                    const options = result.product?.chargingOptions || [];
                    if (current && options.some((item) => item.skuId === current)) return current;
                    // 商户常把 0.01 元测试套餐排在第一位，默认避开它，避免误点购买。
                    const preferred = options.find((item) => !/测试|test/i.test(item.displayName || "")) ?? options[0];
                    return preferred?.skuId || "";
                });
            } catch (loadError) {
                if (sequence !== requestSequence.current) return;
                setError(loadError instanceof Error ? loadError.message : t("account.wallet.opcpay.loadFailed"));
            } finally {
                if (sequence === requestSequence.current && !silent) setLoading(false);
            }
        },
        [t],
    );

    useEffect(() => {
        if (!active) return;
        void load();
        return () => {
            requestSequence.current += 1;
        };
    }, [active, load]);

    useEffect(() => () => stopPolling(), [stopPolling]);

    const startPolling = useCallback(
        (businessNo: string) => {
            stopPolling();
            setPolling(true);
            pollAttempts.current = 0;
            pollTimer.current = window.setInterval(async () => {
                pollAttempts.current += 1;
                try {
                    const latest = await getOpcpayPurchase(businessNo);
                    setPurchase(latest);
                    if (latest.transactionStatus === "PAID") {
                        stopPolling();
                        if (latest.creditedAt) {
                            window.dispatchEvent(new Event("wallet:updated"));
                            message.success(t("account.wallet.opcpay.creditSynced", { count: latest.quotaAmount ?? 0 }));
                        } else {
                            message.info(t("account.wallet.opcpay.creditPending"));
                        }
                        await load(true);
                        return;
                    }
                    if (latest.status === "failed" && !latest.purchaseUrl) {
                        stopPolling();
                        return;
                    }
                } catch {
                    // 轮询失败不改变支付结果；继续按同一业务编号重试。
                }
                if (pollAttempts.current >= POLL_MAX_ATTEMPTS) stopPolling();
            }, POLL_INTERVAL_MS);
        },
        [load, message, stopPolling, t],
    );

    const attachedPurchase = overview?.purchases?.[0];
    useEffect(() => {
        if (!attachedPurchase) return;
        setPurchase((current) => current || attachedPurchase);
        if (attachedPurchase.creditedAt) {
            window.dispatchEvent(new Event("wallet:updated"));
        }
        if (
            !isPurchaseExpired(attachedPurchase) &&
            (attachedPurchase.status === "ready" || attachedPurchase.status === "unknown") &&
            attachedPurchase.skuId &&
            attachedPurchase.actionId
        ) {
            pendingAction.current = { skuId: attachedPurchase.skuId, actionId: attachedPurchase.actionId };
        }
        if (!isPurchaseExpired(attachedPurchase) && attachedPurchase.status === "ready" && attachedPurchase.transactionStatus !== "PAID" && !pollTimer.current) {
            startPolling(attachedPurchase.businessNo);
        }
        // 只在首次进入或列表刷新时挂上最近一笔；轮询状态由 startPolling 自己维护。
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [attachedPurchase?.businessNo]);

    const product: OpcpayProduct | undefined = overview?.product;
    const access: OpcpayAccess | undefined = overview?.access;
    const plans = useMemo(() => product?.chargingOptions || [], [product]);
    const selectedPlan = plans.find((item) => item.skuId === selectedSku);
    const canBuy = Boolean(overview?.configured && overview.capabilities?.purchaseEntry && product?.sellable && selectedPlan);

    const buy = async (forceNew = false) => {
        if (!selectedPlan || buyingRef.current) return;
        buyingRef.current = true;
        const skuId = selectedPlan.skuId;
        // 超时/重试必须复用同一个 actionId；但已过期二维码必须换新 businessNo，不能复用旧单。
        if (forceNew || isPurchaseExpired(purchase)) {
            pendingAction.current = null;
        }
        let actionId = !forceNew && pendingAction.current?.skuId === skuId ? pendingAction.current.actionId : "";
        if (!actionId) {
            actionId = newActionId();
            pendingAction.current = { skuId, actionId };
        }
        setCreating(true);
        try {
            const created = await createOpcpayPurchase({ actionId, skuId });
            setPurchase(created);
            if (created.status === "ready" || created.status === "failed") {
                pendingAction.current = null;
            }
            if (created.purchaseUrl && openedBusinessNo.current !== created.businessNo) {
                openedBusinessNo.current = created.businessNo;
                window.open(created.purchaseUrl, "_blank", "noopener,noreferrer");
            }
            startPolling(created.businessNo);
            await load(true);
        } catch (buyError) {
            const status = buyError instanceof ApiError ? (buyError.status ?? 0) : 0;
            // 4xx 是明确拒绝，可以换新编号；网络错误、408/429/5xx 保留原编号以便恢复。
            if (status >= 400 && status < 500 && status !== 408 && status !== 429 && pendingAction.current?.actionId === actionId) {
                pendingAction.current = null;
            }
            if (buyError instanceof ApiError && buyError.status === 402) {
                message.warning(buyError.message);
            } else {
                message.error(buyError instanceof Error ? buyError.message : t("account.wallet.opcpay.purchaseFailed"));
            }
        } finally {
            buyingRef.current = false;
            setCreating(false);
        }
    };

    if (loading && !overview) {
        return (
            <div className="workspace-wallet-content opcpay-panel">
                <Skeleton active paragraph={{ rows: 6 }} />
            </div>
        );
    }

    if (error && !overview) {
        return (
            <div className="workspace-wallet-content opcpay-panel">
                <div className="opcpay-empty">
                    <span className="opcpay-empty-icon is-error" aria-hidden="true">
                        <CircleAlert />
                    </span>
                    <div>
                        <strong>{t("account.wallet.opcpay.loadFailed")}</strong>
                        <p>{error}</p>
                    </div>
                    <Button icon={<RefreshCw />} onClick={() => void load()}>
                        {t("account.wallet.opcpay.retry")}
                    </Button>
                </div>
            </div>
        );
    }

    if (!overview?.configured) {
        return (
            <div className="workspace-wallet-content opcpay-panel">
                <div className="opcpay-empty">
                    <span className="opcpay-empty-icon" aria-hidden="true">
                        <ShieldCheck />
                    </span>
                    <div>
                        <strong>{t("account.wallet.opcpay.notConfiguredTitle")}</strong>
                        <p>{overview?.message || t("account.wallet.opcpay.notConfiguredHint")}</p>
                        <p className="opcpay-empty-code">
                            <code>opcpay_api_key</code>
                            <span>{t("account.wallet.opcpay.notConfiguredEnvHint")}</span>
                        </p>
                    </div>
                    <Button icon={<RefreshCw />} onClick={() => void load()}>
                        {t("account.wallet.opcpay.retry")}
                    </Button>
                </div>
            </div>
        );
    }

    return (
        <div className="workspace-wallet-content opcpay-panel">
            <div className="opcpay-scroll">
                {overview.message ? (
                    <div className="opcpay-inline-state is-warn">
                        <CircleAlert />
                        <span>{overview.message}</span>
                    </div>
                ) : null}
                <section className={access?.accessGranted ? "opcpay-entitlement is-active" : "opcpay-entitlement"}>
                    <span className="opcpay-entitlement-icon" aria-hidden="true">
                        {access?.accessGranted ? <BadgeCheck /> : <WalletCards />}
                    </span>
                    <div className="opcpay-entitlement-body">
                        <span className="opcpay-eyebrow">{t("account.wallet.opcpay.currentEntitlement")}</span>
                        <strong>{access?.productName || product?.productName || t("account.wallet.opcpay.noProductName")}</strong>
                        <small>
                            {!access
                                ? t("account.wallet.opcpay.entitlementUnavailable")
                                : access.accessGranted
                                  ? access.requiresConsumption
                                      ? t("account.wallet.opcpay.remaining", { count: access.remaining ?? 0, unit: quotaUnit(access.quotaUnit, t) })
                                      : access.validUntil
                                        ? t("account.wallet.opcpay.validUntil", { time: formatTime(access.validUntil) })
                                        : t("account.wallet.opcpay.perpetual")
                                  : t("account.wallet.opcpay.noEntitlement")}
                            {access?.accessGranted && typeof access.total === "number" && typeof access.used === "number"
                                ? ` · ${t("account.wallet.opcpay.usedOf", { used: access.used, total: access.total })}`
                                : ""}
                        </small>
                    </div>
                    <Tag className={`opcpay-state ${access?.accessGranted ? "is-ok" : "is-warn"}`}>{!access ? t("account.wallet.opcpay.txUnknown") : access.accessGranted ? t("account.wallet.opcpay.stateActive") : t("account.wallet.opcpay.statePurchase")}</Tag>
                    {access?.purchaseUrl && overview.capabilities?.purchaseEntry ? (
                        <Button size="small" icon={<ExternalLink />} onClick={() => window.open(access.purchaseUrl, "_blank", "noopener,noreferrer")}>
                            {t("account.wallet.opcpay.openCheckout")}
                        </Button>
                    ) : null}
                </section>

                <section className="opcpay-section">
                    <header className="opcpay-section-head">
                        <div>
                            <h3>{t("account.wallet.opcpay.plans")}</h3>
                            <p>{t("account.wallet.opcpay.plansHint")}</p>
                        </div>
                        <Tag className="opcpay-state is-muted">{product?.sellable ? t("account.wallet.opcpay.statusSellable") : capabilityStatusLabel(product?.capabilityStatus, t)}</Tag>
                    </header>
                    {plans.length ? (
                        <div className="opcpay-plans">
                            {plans.map((plan) => (
                                <button
                                    key={plan.skuId}
                                    type="button"
                                    className={plan.skuId === selectedSku ? "opcpay-plan is-selected" : "opcpay-plan"}
                                    aria-pressed={plan.skuId === selectedSku}
                                    disabled={!product?.sellable}
                                    onClick={() => setSelectedSku(plan.skuId)}
                                >
                                    <span className="opcpay-plan-name">{plan.displayName}</span>
                                    <span className="opcpay-plan-value">{planValue(plan, t)}</span>
                                    <span className="opcpay-plan-foot">
                                        <span className="opcpay-plan-meta">{billingLabel(plan, t)}</span>
                                        <b>{formatOpcpayPrice(plan.price, plan.currency)}</b>
                                    </span>
                                </button>
                            ))}
                        </div>
                    ) : (
                        <div className="opcpay-inline-state">
                            <CircleAlert />
                            <span>{product?.reasonMessage || t("account.wallet.opcpay.noPlans")}</span>
                        </div>
                    )}
                    {product && !product.sellable && plans.length ? (
                        <div className="opcpay-inline-state is-warn">
                            <CircleAlert />
                            <span>{product.reasonMessage || t("account.wallet.opcpay.productUnavailable")}</span>
                        </div>
                    ) : null}
                    <div className="opcpay-buybar">
                        <div className="opcpay-buybar-note">
                            <ShieldCheck />
                            <span>{t("account.wallet.opcpay.paymentNotice")}</span>
                        </div>
                        <Button type="primary" size="large" icon={<Sparkles />} loading={creating} disabled={!canBuy} onClick={() => void buy()}>
                            {t("account.wallet.opcpay.buyWithAlipay")}
                        </Button>
                    </div>
                </section>

                {purchase ? (
                    <section className="opcpay-section opcpay-purchase">
                        <header className="opcpay-section-head">
                            <div>
                                <h3>{t("account.wallet.opcpay.purchaseTitle")}</h3>
                                <p>
                                    {purchase.planName || purchase.skuId} · {purchase.price ? formatOpcpayPrice(purchase.price, purchase.currency || "CNY") : "—"}
                                </p>
                            </div>
                            <Tag className={`opcpay-state ${purchaseTone(purchase)}`}>{purchaseStatusLabel(purchase, t)}</Tag>
                        </header>
                        <div className="opcpay-purchase-body">
                            {isPurchaseExpired(purchase) ? (
                                <div className="opcpay-qr is-expired">
                                    <Clock3 />
                                    <span>{t("account.wallet.opcpay.qrExpiredHint")}</span>
                                </div>
                            ) : qrSource(purchase.purchaseQrCode) ? (
                                <div className="opcpay-qr">
                                    <img src={qrSource(purchase.purchaseQrCode)} alt={t("account.wallet.opcpay.qrAlt")} />
                                    <span>
                                        <QrCode /> {t("account.wallet.opcpay.qrHint")}
                                    </span>
                                </div>
                            ) : null}
                            <div className="opcpay-purchase-meta">
                                <span>
                                    <Clock3 /> {purchase.expireTime ? t("account.wallet.opcpay.expireAt", { time: formatTime(purchase.expireTime) }) : t("account.wallet.opcpay.expireUnknown")}
                                </span>
                                <span>{t("account.wallet.opcpay.businessNo", { no: purchase.businessNo.slice(0, 12) })}</span>
                                {purchase.transactionCheckedAt ? <span>{t("account.wallet.opcpay.checkedAt", { time: formatTime(purchase.transactionCheckedAt) })}</span> : null}
                                {purchase.creditedAt ? <span className="is-note">{t("account.wallet.opcpay.creditSynced", { count: purchase.quotaAmount ?? 0 })}</span> : null}
                                {purchase.message ? <span className="is-note">{purchase.message}</span> : null}
                            </div>
                            <div className="opcpay-purchase-actions">
                                {isPurchaseExpired(purchase) ? (
                                    <Button type="primary" icon={<RefreshCw />} loading={creating} disabled={!canBuy} onClick={() => void buy(true)}>
                                        {t("account.wallet.opcpay.recreateQr")}
                                    </Button>
                                ) : (
                                    <>
                                        {purchase.purchaseUrl && overview.capabilities?.purchaseEntry ? (
                                            <Button icon={<ExternalLink />} onClick={() => window.open(purchase.purchaseUrl, "_blank", "noopener,noreferrer")}>
                                                {t("account.wallet.opcpay.openCheckout")}
                                            </Button>
                                        ) : null}
                                        <Button icon={polling ? <Loader2 className="is-spin" /> : <RefreshCw />} disabled={polling} onClick={() => startPolling(purchase.businessNo)}>
                                            {polling ? t("account.wallet.opcpay.polling") : t("account.wallet.opcpay.refresh")}
                                        </Button>
                                    </>
                                )}
                            </div>
                        </div>
                    </section>
                ) : null}

                <section className="opcpay-section">
                    <header className="opcpay-section-head">
                        <div>
                            <h3>{t("account.wallet.opcpay.records")}</h3>
                            <p>{t("account.wallet.opcpay.recordsHint")}</p>
                        </div>
                    </header>
                    <div className="opcpay-records">
                        <div className="opcpay-record-column">
                            <span className="opcpay-record-title">
                                <ReceiptText /> {t("account.wallet.opcpay.purchaseRecords")}
                            </span>
                            {overview.purchases.length ? (
                                overview.purchases.map((item) => (
                                    <div className="opcpay-record" key={item.businessNo}>
                                        <span className="opcpay-record-main">
                                            <strong>{item.planName || item.skuId}</strong>
                                            <small>
                                                {formatTime(item.createdAt)} · {item.price ? formatOpcpayPrice(item.price, item.currency || "CNY") : "—"}
                                                {item.creditedAt ? ` · ${t("account.wallet.opcpay.creditSynced", { count: item.quotaAmount ?? 0 })}` : ""}
                                            </small>
                                        </span>
                                        <Tag className={`opcpay-state ${purchaseTone(item)}`}>{purchaseStatusLabel(item, t)}</Tag>
                                    </div>
                                ))
                            ) : (
                                <div className="opcpay-record-empty">{t("account.wallet.opcpay.noRecords")}</div>
                            )}
                        </div>
                        <div className="opcpay-record-column">
                            <span className="opcpay-record-title">
                                <BadgeCheck /> {t("account.wallet.opcpay.consumptionRecords")}
                            </span>
                            {overview.consumptions.length ? (
                                overview.consumptions.map((item) => (
                                    <div className="opcpay-record" key={item.businessNo}>
                                        <span className="opcpay-record-main">
                                            <strong>
                                                {item.reason} · {item.amount} {quotaUnit(item.quotaUnit, t)}
                                            </strong>
                                            <small>
                                                {formatTime(item.createdAt)}
                                                {typeof item.remaining === "number" ? ` · ${t("account.wallet.opcpay.remainingShort", { count: item.remaining })}` : ""}
                                            </small>
                                        </span>
                                        <Tag className={`opcpay-state ${consumptionTone(item)}`}>{consumptionStatusLabel(item, t)}</Tag>
                                    </div>
                                ))
                            ) : (
                                <div className="opcpay-record-empty">{t("account.wallet.opcpay.noRecords")}</div>
                            )}
                        </div>
                    </div>
                </section>

                {overview.limitations?.length ? (
                    <p className="opcpay-limitations">{t("account.wallet.opcpay.limitations", { text: overview.limitations.join("；") })}</p>
                ) : null}
            </div>

            {error ? (
                <div className="opcpay-error">
                    <CircleAlert />
                    <span>{error}</span>
                    <Button size="small" icon={<RefreshCw />} onClick={() => void load()}>
                        {t("account.wallet.opcpay.retry")}
                    </Button>
                </div>
            ) : null}
        </div>
    );
}

function quotaUnit(unit: string | undefined, t: TFunction) {
    if (unit === "POINT") return t("account.wallet.opcpay.unitPoint");
    return t("account.wallet.opcpay.unitCount");
}

function planValue(plan: OpcpayPlan, t: TFunction) {
    if (plan.entitlementRule === "QUOTA") {
        return t("account.wallet.opcpay.planQuota", { count: plan.quotaAmount ?? 0, unit: quotaUnit(plan.quotaUnit, t) });
    }
    if (plan.entitlementRule === "FIXED_DURATION") {
        return t("account.wallet.opcpay.planDuration", { period: periodLabel(plan.durationPeriod, t) });
    }
    return t("account.wallet.opcpay.perpetual");
}

function periodLabel(period: string | undefined, t: TFunction) {
    switch (period) {
        case "WEEK":
            return t("account.wallet.opcpay.periodWeek");
        case "MONTH":
            return t("account.wallet.opcpay.periodMonth");
        case "QUARTER":
            return t("account.wallet.opcpay.periodQuarter");
        case "YEAR":
            return t("account.wallet.opcpay.periodYear");
        default:
            return t("account.wallet.opcpay.periodMonth");
    }
}

function billingLabel(plan: OpcpayPlan, t: TFunction) {
    switch (plan.billingMode) {
        case "QUANTITY":
            return t("account.wallet.opcpay.billingQuantity");
        case "ONE_TIME_DURATION":
            return t("account.wallet.opcpay.billingDuration");
        default:
            return t("account.wallet.opcpay.billingOnce");
    }
}

function capabilityStatusLabel(status: string | undefined, t: TFunction) {
    switch (status) {
        case "ENABLED":
            return t("account.wallet.opcpay.statusEnabled");
        case "PENDING":
            return t("account.wallet.opcpay.statusPending");
        case "CONFIGURING":
            return t("account.wallet.opcpay.statusConfiguring");
        case "ACTION_REQUIRED":
            return t("account.wallet.opcpay.statusActionRequired");
        case "DISABLED":
            return t("account.wallet.opcpay.statusDisabled");
        case "TERMINATED":
            return t("account.wallet.opcpay.statusTerminated");
        default:
            return t("account.wallet.opcpay.statusNotConfigured");
    }
}

function purchaseStatusLabel(purchase: OpcpayPurchase, t: TFunction) {
    if (purchase.transactionStatus === "PAID") return t("account.wallet.opcpay.txPaid");
    if (purchase.transactionStatus === "REFUNDED") return t("account.wallet.opcpay.txRefunded");
    if (isPurchaseExpired(purchase)) return t("account.wallet.opcpay.qrExpired");
    if (purchase.transactionStatus === "PENDING") return t("account.wallet.opcpay.txPending");
    if (purchase.status === "failed") return t("account.wallet.opcpay.purchaseFailedStatus");
    if (purchase.status === "unknown") return t("account.wallet.opcpay.txUnknown");
    return t("account.wallet.opcpay.txWaiting");
}

function consumptionStatusLabel(item: OpcpayConsumption, t: TFunction) {
    if (item.status === "succeeded" && item.confirmed) return t("account.wallet.opcpay.consumeSucceeded");
    if (item.status === "failed") return t("account.wallet.opcpay.consumeFailed");
    if (item.status === "processing") return t("account.wallet.opcpay.consumeProcessing");
    if (item.status === "pending") return t("account.wallet.opcpay.consumePending");
    return t("account.wallet.opcpay.txUnknown");
}
