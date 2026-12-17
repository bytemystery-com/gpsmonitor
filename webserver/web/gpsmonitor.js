/*!
 * Copyright (c) 2026 Reiner Pröls
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in
 * all copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
 * SOFTWARE.
 *
 * SPDX-License-Identifier: MIT
 *
 * Author: Reiner Pröls
 */
// GPS monitor main page

/*
* Uncomment line for map you want - and comment out the others !
*/

// mapLibre = new MapLibreMap('gps_map')
mapOpenStreet = new OpenStreetMap('gps_map')
// mapGoogleMap = new GoogleMap('google_map', 10)

// -------------------------------------------------------------------------------
const version = "v1.2";

let updateDataTimer = null;
const debug = 0;
let updateInterval = 1000;
let data_request = null;
let file_request = null;
const gpsViews = new Array();

gpsView = new GpsView("gps_");
gpsViews.push(gpsView);

let usedMap = null
if (isDefined('mapLibre')) {
	usedMap = mapLibre;
} else if (isDefined('mapOpenStreet')) {
	usedMap = mapOpenStreet;
} else if (isDefined('mapGoogleMap')){
	usedMap = mapGoogleMap;
}

function doLoad()
{
	if (isDefined('usedMap'))
		usedMap.Load();

	doLoadGpsViews();
	doStart();
	doPeriodic();
	doLoadFiles("");
	
	if ((tmp = document.getElementById("version")))
		tmp.textContent = version;
}

function doLoadGpsViews()
{
	gpsViews.forEach(function(view)
	{
		view.doInit();
	});
}

function doUpdateGpsViews(sats)
{
	gpsViews.forEach(function(view)
	{
		view.doUpdate(sats);
	});
}

function doGpx(f){
	let ctrl, startDateCtrl = null, endDateCtrl = null;
	let startDateArray, endDateArray;
	startDateCtrl = document.getElementById("startdate");
	endDateCtrl = document.getElementById("enddate");
	const params = new URLSearchParams({
		s: startDateCtrl.value,
		e: endDateCtrl.value,
	});

	const request = new XMLHttpRequest();
	request.open("GET", "export?" + params.toString());

	noCacheInRequest(request);
	request.responseType = "blob";

	request.onload = function() {
		if (request.status === 200) {
			let filename = "download";

			const disposition = request.getResponseHeader("Content-Disposition");
			const match = disposition?.match(/filename="?([^";]+)"?/i);

			if (match) {
				filename = match[1];
			}

			f(request.response, filename)
		}
	};
	request.send();
}

function doGpxExport(){
	doGpx(function(data, name){
		const url = URL.createObjectURL(data);
		const a = document.createElement("a");

		a.href = url;
		a.download = name;

		document.body.appendChild(a);
		a.click();
		a.remove();

		setTimeout(() => URL.revokeObjectURL(url), 1000);
	})
}

function doGpxOpen(){
	doGpx(function(data, name){
		doOpenGpx(data, name)
	})
}

async function doOpenGpx(gpxBlob, filename = "track.gpx") {
    // 1. Sicherstellen, dass filename auf .gpx endet (Pflicht für die Formaterkennung)
    if (!filename || !filename.toLowerCase().endsWith(".gpx")) {
        filename = (filename || "track") + ".gpx";
    }

    const gpxText = await gpxBlob.text();
	const timeMatch = gpxText.match(/<time>([^<]+)<\/time>/);
	const trackDate = timeMatch ? new Date(timeMatch[1]) : new Date();
	const offsetHours = -(trackDate.getTimezoneOffset() / 60);

    const form = document.createElement("form");
    form.method = "POST";
    form.enctype = "multipart/form-data"; // Verhindert URL-Encoding-Aufblähung bei großen Dateien
    form.action = "https://www.gpsvisualizer.com/map";
    form.target = "tab_gpx_open";

	const fields = {
		format: "leaflet",
		units: "metric",
		time_offset: offsetHours.toString(),

		// Höhenprofil aktivieren & fehlende Höhen automatisch ergänzen
		add_elevation: "no",       // "no" falls deine GPX bereits gute <ele>-Werte hat
		profile_allow: "1",          // Aktiviert das Höhenprofil
		profile_visible: "1",        // Klappt das Höhenprofil direkt beim Laden auf

		trk_as_wpt: "time",             // "1" = Punkte ohne Namen, "time" = mit Zeitstempel, "num" = durchnummeriert
		wpt_icon: "circle",          // Zeichnet saubere kleine Kreise statt großer Pins
		wpt_scale: "0.7",  

		trk_colorize: "none",
        colorize_min: "0",
        colorize_max: "10",
        trk_width: "4",
        trk_stats: "1",
		trk_legend: "1",
		filename: filename,
		data: gpxText,
		submitted: "Draw the map"
	};

    for (const [name, value] of Object.entries(fields)) {
        const input = document.createElement("input");
        input.type = "hidden";
        input.name = name;
        input.value = value;
        form.appendChild(input);
    }

    document.body.appendChild(form);
    form.submit();
    document.body.removeChild(form);
}

function doRestart()
{
	var restart_request = new XMLHttpRequest();
	restart_request.open("GET","restart", true);
	noCacheInRequest(restart_request);
	restart_request.responseType = "text";
	restart_request.onload = function()
	{
		document.body.style.cursor = "default";
		window.location.href = "restart.html"
	}
	document.body.style.cursor = "wait";
	restart_request.send();
}

function doPoweroff()
{
	var poweroff_request = new XMLHttpRequest();
	poweroff_request.open("GET","poweroff", true);
	noCacheInRequest(poweroff_request);
	poweroff_request.responseType = "text";
	poweroff_request.onload = function()
	{
		document.body.style.cursor = "default";
		window.location.href = "about:blank"
	}
	document.body.style.cursor = "wait";
	poweroff_request.send();
}

function doCfg()
{
	window.location.href = "config.html";
}

function doStart()
{
	if (!updateDataTimer)
		updateDataTimer = setInterval(function(){doPeriodic()}, updateInterval);
}

function kB2Str(kbSize)
{
	if (kbSize < 1024)
		return kbSize + " kB";
	
	else if (kbSize < 1024*1024)
		return (kbSize/1024).toFixed(2) + " MB";
	
	else if (kbSize < 1024*1024*1024)
		return (kbSize/(1024*1024)).toFixed(2) + " GB";

	else if (kbSize < 1024*1024*1024*1024)
		return (kbSize/(1024*1024*1024)).toFixed(2) + " TB";
	else if (kbSize < 1024*1024*1024*1024*1024)
		return (kbSize/(1024*1024*1024*1024)).toFixed(2) + " PB";
	else if (kbSize < 1024*1024*1024*1024*1024*1024)
		return (kbSize/(1024*1024*1024*1024*1023)).toFixed(2) + " EB";
	else
		return "???";
}

function doPeriodic()
{
	if (data_request == null)
	{
		data_request = new XMLHttpRequest();
		data_request.open("GET","update", true);
		noCacheInRequest(data_request);
		data_request.responseType = "text";
		data_request.onerror = function()
		{
			log("Error in data request");
			data_request = null;
		}
		data_request.onabort = function()
		{
			log("Abort data request");
			data_request = null;
		}

		data_request.onload = function()
		{
			if (data_request.response)
			{
				var json = JSON.parse(data_request.response);
				// log(data_request.response);
				if (json.config.update_interval !== undefined)
				{
					var interval = parseInt(json.config.update_interval);
					if (interval != updateInterval)
					{
						updateInterval = interval;
						clearInterval(updateDataTimer);
						updateDataTimer = setInterval(function(){doPeriodic()}, updateInterval);
					}
				}

				setValue("sysstat_uptime", "sysstat_tr_uptime", json.status.uptime, null);
				if (json.status.raspi !== undefined)
				{
					const raspi = json.status.raspi
					if (tmp = document.getElementById("sysstat_fan"))
						tmp.textContent = json.status.raspi.fan >= 0 ? json.status.raspi.fan + " rpm" : "---";
					setValue("sysstat_cpu", "sysstat_tr_cpu", raspi.cpu, (val) =>  (val/10.0).toFixed(1) + " %");
					setValue("sysstat_cpu_freq", "sysstat_tr_cpu_freq", raspi.cpu_freq, (val) =>  (val/1000.0).toFixed(2) + " GHz");
					setValue("sysstat_temperature", "sysstat_tr_temperature", raspi.temp, (val) =>  (val/10.0).toFixed(1) + " °C");
					setValue("sysstat_5volt", "sysstat_tr_5volt", raspi.voltage_5, (val) =>  (val/1000.0).toFixed(2) + " V");
					setValue("sysstat_3volt", "sysstat_tr_3volt", raspi.voltage_3, (val) =>  (val/1000.0).toFixed(2) + " V");
					setValue("sysstat_max_current", "sysstat_tr_max_current", raspi.max_current, (val) =>  (val/1000.0).toFixed(1) + " A");
					setValue("sysstat_serial", "sysstat_tr_serial", raspi.serial, null);
					setValue("sysstat_throttle", "sysstat_tr_throttle", raspi.throttle, (val) => val.toString(16).padStart(8, "0"));
					setValue("sysstat_version", "sysstat_tr_version", raspi.version, (val) => {
						const major = (raspi.version >> 8) & 0xFF;
						const minor = raspi.version & 0xFF;
						return major + "." + minor;
					});
					if (raspi.ram_u !== undefined && raspi.ram_t !== undefined)
						setValue("sysstat_ram", "sysstat_tr_ram", raspi.ram_u, (val) => kB2Str(val) + " / " + kB2Str(raspi.ram_t));
					else 
						hideElement("sysstat_tr_ram")
					if (json.status.sd !== undefined)
					{
						if ((tmp = document.getElementById("sysstat_sd")))
							tmp.textContent = kB2Str(json.status.sd.free) + " / " + kB2Str(json.status.sd.total);
					}
					else
					{
						if ((tmp = document.getElementById("sysstat_tr_sd")))
							tmp.style.display = 'none';
					}
					if (raspi.wifi_strength !== undefined && raspi.wifi_rx !== undefined && raspi.wifi_tx !== undefined)
						setValue("sysstat_wifi", "sysstat_tr_wifi", raspi.wifi_strength, (val) => val + " dBm / " + kB2Str(raspi.wifi_rx + raspi.wifi_tx));
					else
						hideElement("sysstat_tr_wifi")
					if (raspi.tty_cfg !== undefined && raspi.tty_rx !== undefined && raspi.tty_tx !== undefined)
						setValue("sysstat_tty", "sysstat_tr_tty", raspi.tty_cfg, (val) => `${raspi.tty_rx} / ${raspi.tty_tx} / ${raspi.tty_cfg}`);
					else
						hideElement("sysstat_tr_wifi")
				}
				// GPS data
				setValue("summary_version", "summary_tr_version", json.status.version, null);
				if (json.data?.gps !== undefined) {
					const gps = json.data.gps
					setValue("summary_latitude", "summary_tr_latitude", gps.la, (val) => val.toFixed(6));
					setValue("summary_longitude", "summary_tr_longitude", gps.lo, (val) => val.toFixed(6));
					setValue("summary_height", "summary_tr_height", gps.al, (val) => val.toFixed(1) + " m");
					setValue("summary_speed", "summary_tr_speed", gps.sp, (val) => val.toFixed(2) + " m/s");
					setValue("summary_course", "summary_tr_course", gps.co, (val) => {
						let v= "---"
						if (val !== null) {
							v = val.toFixed(2) + " °";
							if (gps.mv !== undefined && gps.mv !== null) {
								v += " / " + gps.mv.toFixed(2) + " °"
							} else {
								v += " / --- "
							}
						}
						return v
					})
					setValue("summary_mode", "summary_tr_mode", gps.mo, (val) => {
						let mode = ""
						switch (val) {
							case 0:
								mode = "No fix"
								break
							case 1:
								mode = "2D"
								break
							case 3:
								mode = "3D"
								break
							default :
								mode = "!!!"
								break
						}
						if (gps.qu !== undefined){
							mode += " / "
							switch (gps.qu) {
								case 0:
									mode += "No fix"
									break
								case 1:
									mode += "Normal fix"
									break
								case 2:
									mode += "Diff Fix"
									break
								case 3:
									mode += "PPS Fix"
									break
								case 4:
									mode += "RTK Fix"
									break
								case 5:
									mode += "RTK Float"
									break
								case 6:
									mode += "Estimated"
									break
								case 7:
									mode += "Manual"
									break
								case 8:
									mode += "Simulation"
									break
								default :
									mode += "!!!"
									break
							}
						}
						return mode
					});
					setValue("summary_nsats", "summary_tr_nsats", gps.su, (val) => val + " / " + (gps.st != null ? gps.st : "---"));
					if (gps.stla != null || gps.stlo != null || gps.stal != null) {
						let tmp = document.getElementById('summary_tr_stdlatitude') 
						if (tmp)
							tmp.style.display = ""
						tmp = document.getElementById('summary_tr_stdlongitude') 
						if (tmp)
							tmp.style.display = ""
						tmp = document.getElementById('summary_tr_stdaltitude') 
						if (tmp)
							tmp.style.display = ""

						tmp = document.getElementById('summary_tr_vdop') 
						if (tmp)
							tmp.style.display = "none"
						tmp = document.getElementById('summary_tr_hdop') 
						if (tmp)
							tmp.style.display = "none"
						tmp = document.getElementById('summary_tr_pdop') 
						if (tmp)
							tmp.style.display = "none"
						setValue("summary_stdlatitude", "summary_tr_stdlatitude", gps.stla, (val) => val.toFixed(2) + " / " + (2*val).toFixed(2) + " m");
						setValue("summary_stdlongitude", "summary_tr_stdlongitude", gps.stlo, (val) => val.toFixed(2) + " / " + (2*val).toFixed(2) + " m");
						setValue("summary_stdaltitude", "summary_tr_altitude", gps.stal, (val) => val.toFixed(1) + " / " + (2*val).toFixed(1) + " m");
					} else {
						let tmp = document.getElementById('summary_tr_stdlatitude') 
						if (tmp)
							tmp.style.display = "none"
						tmp = document.getElementById('summary_tr_stdlongitude') 
						if (tmp)
							tmp.style.display = "none"
						tmp = document.getElementById('summary_tr_stdaltitude') 
						if (tmp)
							tmp.style.display = "none"

						tmp = document.getElementById('summary_tr_vdop') 
						if (tmp)
							tmp.style.display = ""
						tmp = document.getElementById('summary_tr_hdop') 
						if (tmp)
							tmp.style.display = ""
						tmp = document.getElementById('summary_tr_pdop') 
						if (tmp)
							tmp.style.display = ""
						setValue("summary_vdop", "summary_tr_vdop", gps.vd, (val) => val.toFixed(2));
						setValue("summary_hdop", "summary_tr_hdop", gps.hd, (val) => val.toFixed(2));
						setValue("summary_pdop", "summary_tr_pdop", gps.pd, (val) => val.toFixed(2));
					}
					setValue("summary_errors", "summary_tr_errors", gps.er, null);
					setValue("summary_date", "summary_tr_date", gps.dt, (val) => {
						const date = new Date(val);

						const formattedString = new Intl.DateTimeFormat('de-De', {
							weekday: 'short', // "Mo"
							day: 'numeric',   // "2" (ohne führende Null)
							month: 'numeric', // "11"
							year: 'numeric'   // "2026"
						}).format(date);
						return formattedString
					});
					setValue("summary_time", "summary_tr_time", gps.dt, (val) => {
						const date = new Date(val);

						const formattedString = new Intl.DateTimeFormat('de-De', {
							hour: '2-digit',   // "20"
							minute: '2-digit', // "03"
							second: '2-digit', // "12"
							hour12: false      // Erzwingt 24-Stunden-Format
						}).format(date);
						return formattedString
					});
					if (json.data?.ver !== undefined) {
						const ver = json.data.ver;
						if (ver?.qtm != null) {
							setValue("summary_model", "summary_tr_model", ver.qtm.model, null)
						} else if (ver?.ubx != null) {
							setValue("summary_model", "summary_tr_model", ver.ubx.model, null)
						} else if (ver?.uni != null) {
							setValue("summary_model", "summary_tr_model", ver.uni.model, null)
						} else {
							setValue("summary_model", "summary_tr_model", null, null)
						}
					} else {
							setValue("summary_model", "summary_tr_model", null, null)
					}
					UpdateMap(gps.la, gps.lo);
				}
				if (json.data?.sats) {
					// console.log(json.data.sats)
					doUpdateGpsViews(json.data.sats)
				}
			} // response != NULL

			data_request = null;
		}
		data_request.send();
	}
}

function UpdateMap(la, lo) {
	if (la != null && lo != null && isDefined('usedMap'))
		usedMap.SetPosition(la, lo);
}

function isDefined(variableName) {
    try {
        // eval fängt den globalen und lokalen Scope (let, const, var) ab
        return eval(`typeof ${variableName}`) !== 'undefined' && eval(variableName) !== null;
    } catch (e) {
        // Falls die Variable gar nicht deklariert ist, fliegst du ins catch und gibst false zurück
        return false; 
    }
}

function pad(num, size)
{
    var s = num + "";
    while (s.length < size)
		s = "0" + s;
    return s;
}

function doUpdate()
{
	var tmp = document.getElementById("update_file_upload");
	if (tmp)
	{
		var request = new XMLHttpRequest();
		request.open("POST", "firmwareupdate", true);
		noCacheInRequest(request);
		request.responseType = "text";
		request.onload = function()
		{
			document.body.style.cursor = "default";
			window.location.href = "update.html"
		}
			
		var data = new FormData();
		data.append("firmwarefile", tmp.files[0])
		document.body.style.cursor = "wait";
		request.send(data);
	}
	return false;
}

function noCacheInRequest(request)
{
	request.setRequestHeader("Cache-Control", "no-cache")
	request.setRequestHeader("Pragma", "no-cache")
}

function log(msg)
{
	if (debug && window.console)
		console.log(msg);
}

function hideElement(id) {
	const tmp = document.getElementById(id) 
	if (tmp)
		tmp.style.display = 'none';
}

function setValue(id, container, val, convert) {
	const tmp = document.getElementById(id) 
	if (!tmp) return
	if (val === undefined) {
		hideElement(container)
	} else {
		if (val == null) {
			tmp.textContent = "---";
		} else {
			if (convert && (typeof convert === 'function'))
				val = convert(val)
			tmp.textContent = val;
		}
	}
}

function doLoadFiles(start_dir)
{
	if (file_request == null)
	{
		file_request = new XMLHttpRequest();
		file_request.open("GET","listsd?dir=" + start_dir, true);
		noCacheInRequest(file_request);
		file_request.responseType = "text";
		file_request.onerror = function()
		{
			log("Error in file request");
			file_request = null;
		}
		file_request.onabort = function()
		{
			log("Abort file request");
			file_request = null;
		}

		file_request.onload = function()
		{
			if (file_request.response)
			{
				const json = JSON.parse(file_request.response);
				log(file_request.response);
				if (tmp = document.getElementById("files"))
				{
					while (tmp.firstChild)
						tmp.removeChild(tmp.firstChild);
					for (let index=0; index < json.dirs.length; index++)
					{
						const item = document.createElement("a");
						item.setAttribute("class", "dir");
						// item.setAttribute("href", "");
						item.setAttribute("onclick", "doLoadFiles(\"" + json.path + "/" + json.dirs[index].name + "\")");
						item.innerHTML = json.dirs[index].name;
						tmp.appendChild(item);
						tmp.appendChild(document.createElement("br"));
					}
					for (let index=0; index < json.files.length; index++)
					{
						const item = document.createElement("a");
						item.setAttribute("class", "file");
						item.setAttribute("href", "getsd?file=" + json.path + "/" + json.files[index].name);
						if (!json.files[index].name.toLowerCase().endsWith(".png"))
    						item.setAttribute("download", json.files[index].name);						
						item.innerHTML = json.files[index].name;
						tmp.appendChild(item);
						tmp.appendChild(document.createElement("br"));
					}
				}
			} // response != NULL

			file_request = null;
		}
		file_request.send();
	}
}
