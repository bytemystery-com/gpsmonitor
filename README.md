
# GPS Monitor

![alt text](/webserver/web/favicon.png "Logo")

GPS Monitor is a private project for displaying information received from a GPS receiver.

I run it on a Raspberry Pi 5 using a serial interface.

The project includes an NMEA parser, which has been tested with a u-blox NEO-M9N receiver.

The main page displays the most important GPS information. There is also a satellite view (skyplot), which is generated dynamically as an SVG using JavaScript. The SVG can also be exported.
When hovering over a satellite, a tooltip displays additional information.  

Additionally, a small map displays the current position.

In `gpsmonitor.js`, you can configure which map provider to use:

- MapLibre
- OpenStreetMap
- Google Maps (embedded via iframe)

Since Google Maps does not offer a free API for this purpose, I use the simple iframe approach.

To prevent unnecessary flickering, the map is only updated when the position changes by more than 10 metres.

## GPS track recording and export

GPS position data is automatically recorded to the SD card every 5 seconds.
The recorded data is stored in a semicolon-separated text file and includes:

- System date and time
- GPS date and time
- Latitude, longitude and altitude
- Speed, course and magnetic variation
- Fix mode and fix quality
- Number of satellites used and visible
- Position accuracy (latitude, longitude and altitude standard deviation)
- VDOP, HDOP and PDOD
- GPS receiver model and error count

The recording format includes a header describing the data fields and the meaning of the GPS mode and quality values.

### GPS track export

Previously recorded GPS data can be exported for any selected time period. Simply select a start and end date/time in the Export section.
Two options are available:

- **Export:** Exports the selected GPS track as a GPX 1.1 file for download.
- **Open:** Transfers the selected track data to [GPS Visualizer](https://www.gpsvisualizer.com/map), where the track can be displayed on a map.

The GPX export contains the following information for each track point:

- Latitude and longitude
- Altitude
- GPS timestamp (UTC)
- Fix type (2D or 3D)
- Number of satellites
- HDOP, VDOP and PDOP
- Speed and course (using Garmin TrackPoint Extensions)

The GPX file can be used with GPS applications and mapping services that support the GPX 1.1 format.
This allows previously recorded journeys to be reviewed and analyzed independently of the GPS receiver.
GPS position data is automatically recorded to the SD card every 5 seconds.
The recorded data is stored as a semicolon-separated text file and includes:

- System date and time
- GPS date and time
- Latitude, longitude and altitude
- Speed, course and magnetic variation
- Fix mode and fix quality
- Number of satellites used and visible
- Position accuracy (latitude, longitude and altitude standard deviation)
- VDOP, HDOP and PDOD
- GPS receiver model and error count

The recording format also includes a header describing the data fields and the meaning of the GPS mode and quality values.
The recorded data can be used to create GPS tracks for any selected time period.
In the Export section, simply select a start and end date/time to define the desired period.
Two options are available:

- **Export:** Exports the selected GPS track as a GPX file, which can be downloaded and used with other GPS applications.
- **Open:** Transfers the selected track data to [GPS Visualizer](https://www.gpsvisualizer.com/map), where the track can be displayed on a map.

The GPX export includes position, altitude, timestamp and additional GPS information such as speed, fix type, number of satellites and HDOP.
This makes it possible to review previously recorded journeys without requiring a permanent connection to the GPS receiver.
GPS position data is automatically recorded to the SD card every 5 seconds.
The recorded data can be used to create GPS tracks for any selected time period.
In the Export section, simply select a start and end date/time to define the desired period.

## Tested reveivers

- ublox
  - Neo-M9N
  - MAX M10S
- Quectel
  - LC29HEA
  - LC29HAA

Author: Reiner Pröls  
License: MIT  

## Photos

![alt text](/doc/fotos/m9n.jpg "M9N receiver")
![alt text](/doc/fotos/m10s.jpg "M10S receiver")
![alt text](/doc/fotos/lc29hea.jpg "LC29HEA receiver")
![alt text](/doc/fotos/lc29haa.jpg "LC29HAA receiver")

## Screenshots

![alt text](/screenshots/main.jpg "Main page (M9N)")
![alt text](/screenshots/main_LC29EA.jpg "Main page (LC29EA)")
![alt text](/screenshots/main_LC29AA_zero.jpg "Main page (LC29AA on Rasperry Pi Zero 2W)")
![alt text](/screenshots/sat.jpg "Sky view")
![alt text](/screenshots/tooltip.jpg "Tooltip")

## GPX

[Example GPX](/example/example.gpx "Example GPX")

## Links

- [Readme](https://bytemystery-com.github.io/gpsmonitor/)
- [Repository](https://github.com/bytemystery-com/gpsmonitor/)

© Copyright Reiner Pröls, 2026-2027
