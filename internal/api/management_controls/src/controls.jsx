import React, {useEffect, useMemo, useRef, useState} from 'react';
import {createRoot} from 'react-dom/client';
import {flushSync} from 'react-dom';
import {Selector} from '@astryxdesign/core/Selector';
import {Typeahead} from '@astryxdesign/core/Typeahead';
import {SegmentedControl, SegmentedControlItem} from '@astryxdesign/core/SegmentedControl';
import {ManagementTheme, hostMode} from './theme-bridge.jsx';

const roots = new Map();
let observer, media;
const item = row => {
  const name = row.user_name || row.display_name;
  return {id: row.client_id, label: name && name !== row.client_id ? name + ' · ' + row.client_id : row.client_id};
};

function Filters({filters = {}, periods = [], tenants = [], selectedUser = null,
  onChange, loadUsers, scopeKey = '', contextNote = '', mode, locale, text, reportSearchError}) {
  const latest = useRef(loadUsers); latest.current = loadUsers;
  const number = new Intl.NumberFormat(locale);
  const [status, setStatus] = useState({total: null, error: false});
  useEffect(() => setStatus({total: null, error: false}), [scopeKey]);
  const source = useMemo(() => {
    let generation = 0;
    const search = async query => {
      const call = ++generation;
      try {
        const result = await latest.current?.(query);
        if (call !== generation) return [];
        setStatus({total: result?.total ?? 0, error: false});
        return (result?.rows || []).map(item);
      } catch {
        if (call === generation) {
          setStatus({total: null, error: true});
          reportSearchError?.();
        }
        return [];
      }
    };
    return {search, bootstrap: () => search(''), cancel: () => {generation++;}};
  }, [scopeKey]);
  const selected = useMemo(() => filters.client ? item(selectedUser || {client_id: filters.client}) : null,
    [filters.client, selectedUser?.client_id, selectedUser?.user_name, selectedUser?.display_name]);
  const change = patch => onChange?.(patch);
  const [compact, setCompact] = useState(false);
  useEffect(() => {
    const narrow = matchMedia(locale.startsWith('zh') ? '(max-width: 23rem)' : '(max-width: 46rem)');
    const update = () => setCompact(narrow.matches);
    update();
    narrow.addEventListener('change', update);
    return () => narrow.removeEventListener('change', update);
  }, [locale]);
  const quick = periods.slice(0, compact ? 3 : 5), more = periods.slice(quick.length);
  const quickValue = quick.some(([value]) => value === filters.preset) ? filters.preset : '';
  if (typeof CSSScopeRule === 'undefined' || !CSS.supports('color', 'light-dark(white, black)') || !('showPopover' in HTMLElement.prototype))
    return <p role="alert">{text("history.controlsUnsupported")}</p>;
  return <ManagementTheme mode={mode}><section className="ax-management-controls"
    data-astryx-theme="neutral" data-theme={mode} style={{colorScheme: mode}} aria-label={text("history.controlsLabels")}>
    <div className="ax-management-range-row">
      <SegmentedControl value={quickValue} label={text("history.timeRange")} layout="hug" size="lg"
        onChange={preset => change({preset})}>
        {quick.map(([value, label]) => <SegmentedControlItem key={value} value={value} label={text(label)} />)}
      </SegmentedControl>
      <Selector label={text("history.moreDates")} isLabelHidden placeholder={text("history.moreDates")}
        value={quickValue ? '' : filters.preset} options={more.map(([value, key]) => ({value, label: text(key)}))}
        onChange={preset => change({preset})} variant="secondary" presentation="adaptive" size="lg" />
      <span className="ax-management-range-note">{text("history.beijingTime")}</span>
    </div>
    <div className="ax-management-fields">
      <div className="ax-management-field"><Selector label={text("history.filterTenant")} options={tenants}
        value={filters.attribution === 'unknown' ? '__unknown__' : filters.tenant || ''}
        onChange={tenant => change(tenant === '__unknown__' ? {tenant: '', attribution: 'unknown'} : {tenant, attribution: ''})}
        size="lg" width="100%" hasSearch searchPlaceholder={text("history.tenantSearchPlaceholder")} emptySearchText={text("history.noMatchingTenant")} /></div>
      <div className="ax-management-field ax-management-user-field"><Typeahead key={scopeKey}
        label={text("history.filterUser")} searchSource={source} value={selected} onChange={row => change({client: row?.id || ''})}
        size="lg" width="100%" hasEntriesOnFocus minQueryLength={0} maxMenuItems={50} hasClear
        placeholder={text("history.userSearchPlaceholder")} emptySearchText={status.error ? text("history.searchFailed") : text("history.noMatchingUsers")} />
        <p className="ax-management-context" role="status">{status.error ? text("history.userSearchFailed") :
          status.total != null ? text('history.userSearchResults', {shown: number.format(Math.min(status.total, 50)), total: number.format(status.total)}) : contextNote}</p>
      </div>
    </div>
  </section></ManagementTheme>;
}
function render(entry) {flushSync(() => entry.root.render(<Filters {...entry.props} mode={hostMode()} />));}
function updateTheme() {for (const entry of roots.values()) render(entry);}
function observe() {
  if (observer) return;
  observer = new MutationObserver(updateTheme); media = matchMedia('(prefers-color-scheme: dark)');
  media.addEventListener('change', updateTheme);
  observer.observe(document.documentElement, {attributes: true, attributeFilter: ['data-theme', 'class', 'style']});
}
function unmount(element) {
  const entry = roots.get(element); if (!entry) return;
  roots.delete(element); entry.root.unmount(); element.removeAttribute('data-astryx-mounted');
  if (!roots.size && observer) {observer.disconnect(); observer = null; media.removeEventListener('change', updateTheme); media = null;}
}
function mountFilters(element, props) {
  if (!element || element.nodeType !== 1) throw new TypeError('Management controls need a div host');
  observe(); let entry = roots.get(element);
  if (!entry) {entry = {root: createRoot(element), props}; roots.set(element, entry);} else entry.props = props;
  element.dataset.astryxMounted = 'true'; render(entry); return () => unmount(element);
}
window.CPAMCAstryx = Object.freeze({mountFilters, unmount,
  metadata: () => ({library: '@astryxdesign/core', version: '0.7.16', react: React.version})});
